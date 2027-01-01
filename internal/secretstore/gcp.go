package secretstore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// GCPMissRetry is how long a gcp store answers "not found" for a name from
// memory before it asks Secret Manager again.
const GCPMissRetry = 10 * time.Second

// GCPFailRetry is how long a gcp store answers from the value it holds after
// a failed read of it before it reads again.
const GCPFailRetry = MinRefresh

// gcpMaxSecretID is Secret Manager's limit on a secret id.
const gcpMaxSecretID = 255

// gcpEndpoint is Secret Manager's REST API.
const gcpEndpoint = "https://secretmanager.googleapis.com/v1/"

// gcpScope is the OAuth scope the store's access tokens are minted for.
const gcpScope = "https://www.googleapis.com/auth/cloud-platform"

// gcpMaxResponse bounds a response body; a secret's payload is at most 64 KiB.
const gcpMaxResponse = 1 << 20

// gcpCredentialTypes are the Google credentials JSON types a cred may hold:
// those exchange: gcp takes (internal/jam/gcpcred.go).
var gcpCredentialTypes = []google.CredentialsType{
	google.ServiceAccount,
	google.AuthorizedUser,
	google.ExternalAccount,
	google.ImpersonatedServiceAccount,
}

var gcpNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func init() { Register(KindGCP, newGCP) }

// GCP is the gcp kind: Google Secret Manager. A credential is the secret
// <prefix><name>, and its value the latest version. The store keeps each value
// it read and reads the latest version again every refresh; a failed read keeps
// the value it has. It never lists secrets.
type GCP struct {
	name     string
	project  string
	prefix   string
	cred     string
	writable bool
	refresh  time.Duration
	deps     Deps
	endpoint string // gcpEndpoint; a test seam

	// newTokenSource builds the token source for a credentials JSON, or for
	// Application Default Credentials when data is nil; a test seam.
	newTokenSource func(data []byte) (oauth2.TokenSource, error)
	// transport is the HTTP transport under the OAuth one; nil means
	// http.DefaultTransport. A test seam.
	transport http.RoundTripper

	srcMu   sync.Mutex
	credFn  func(ctx context.Context) ([]byte, error) // set by BindGCPCreds
	src     oauth2.TokenSource
	srcCred []byte // the cred value src was built from

	mu     sync.Mutex
	held   map[string]gcpEntry
	missed map[string]time.Time // names not found, and when
	gen    uint64               // counts the writes to held

	// A report waits in queued until the goroutine in reporting delivers it
	// with mu released, so Deps.Report may call back into the store.
	queued    []error
	reporting bool
	failing   bool
}

// gcpEntry is a value the store holds.
type gcpEntry struct {
	sec Secret
	due time.Time // when to read it again
	gen uint64    // the write that stored it
}

var (
	_ Writer  = (*GCP)(nil)
	_ Watcher = (*GCP)(nil)
	_ Prober  = (*GCP)(nil)
)

func newGCP(c Config, d Deps) (Store, error) {
	refresh, err := c.RefreshInterval()
	if err != nil {
		return nil, err
	}
	return &GCP{
		name: c.Name, project: c.Project, prefix: c.Prefix, cred: c.Cred,
		writable: c.Writable, refresh: refresh, deps: d, endpoint: gcpEndpoint,
		newTokenSource: gcpTokenSource,
		held:           map[string]gcpEntry{}, missed: map[string]time.Time{},
	}, nil
}

func (g *GCP) Name() string { return g.name }
func (g *GCP) Kind() string { return KindGCP }

// Writable reports whether the config lets the console add versions.
func (g *GCP) Writable() bool { return g.writable }

// Cred is the credential holding the store's Google credentials JSON; "" means
// Application Default Credentials.
func (g *GCP) Cred() string { return g.cred }

// BindGCPCreds lets each gcp store in c that names a cred read it from the
// chain's file stores, in order, at each use. It checks now that one of them
// has it, so a missing cred fails serve at startup. Serve calls it once, after
// Open.
func BindGCPCreds(ctx context.Context, c Chain) error {
	var files Chain
	for _, s := range c {
		if s.Kind() == KindFile {
			files = append(files, s)
		}
	}
	for _, s := range c {
		g, ok := s.(*GCP)
		if !ok || g.cred == "" {
			continue
		}
		cred := g.cred
		fn := func(ctx context.Context) ([]byte, error) {
			sec, _, ok, err := files.Lookup(ctx, cred)
			if err != nil {
				return nil, fmt.Errorf("cred: %w", err)
			}
			if !ok {
				return nil, fmt.Errorf("cred %q: no file store has it", cred)
			}
			return sec.Value, nil
		}
		if _, err := fn(ctx); err != nil {
			return fmt.Errorf("secret store %q: %w", g.name, err)
		}
		g.srcMu.Lock()
		g.credFn = fn
		g.srcMu.Unlock()
	}
	return nil
}

// secretID is name's secret id; ok is false for a name no gcp store can hold.
func (g *GCP) secretID(name string) (string, bool) {
	id := g.prefix + name
	if !gcpNameRE.MatchString(name) || len(id) > gcpMaxSecretID {
		return "", false
	}
	return id, true
}

// Lookup returns the value it holds for name, reading the latest version again
// when refresh has passed. A failed read keeps the value it holds, and the store
// answers from it for GCPFailRetry before it reads again. A name it doesn't hold
// is read now, unless it wasn't found in the last GCPMissRetry.
//
// It answers from memory before it looks at ctx, so a lookup that used up a
// shared deadline doesn't fail later names the store holds. With ctx done, a
// held value whose refresh has passed is returned as a failed read would.
func (g *GCP) Lookup(ctx context.Context, name string) (Secret, bool, error) {
	id, ok := g.secretID(name)
	if !ok {
		return Secret{}, false, nil
	}
	now := g.deps.now()
	g.mu.Lock()
	if sec, ok, known := g.memoryLocked(name, now); known {
		g.mu.Unlock()
		return sec, ok, nil
	}
	e, held := g.held[name]
	if err := ctx.Err(); err != nil {
		g.mu.Unlock()
		if held {
			return e.sec.clone(), true, nil
		}
		return Secret{}, false, err
	}
	if held {
		g.claimLocked(name, now)
	}
	g.mu.Unlock()

	sec, ok, err := g.read(ctx, name, id)
	if err != nil && held {
		g.mu.Lock()
		e, held = g.held[name]
		g.mu.Unlock()
		if held {
			return e.sec.clone(), true, nil
		}
	}
	return sec, ok, err
}

// Exists asks Secret Manager whether name's secret has a latest version that
// can be read, without reading its value: it gets the version's metadata, which
// needs secretmanager.versions.get. It neither holds nor remembers what it
// learns, so the name is not read again on refresh, and a miss doesn't make
// Lookup answer "not found" from memory. A failure is returned, not reported.
// Like Lookup, it answers from memory before it looks at ctx, and with ctx done
// it says a held name exists even when its refresh has passed.
func (g *GCP) Exists(ctx context.Context, name string) (bool, error) {
	id, ok := g.secretID(name)
	if !ok {
		return false, nil
	}
	g.mu.Lock()
	_, ok, known := g.memoryLocked(name, g.deps.now())
	_, held := g.held[name]
	g.mu.Unlock()
	if known {
		return ok, nil
	}
	if err := ctx.Err(); err != nil {
		if held {
			return true, nil
		}
		return false, err
	}
	var resp struct {
		State string `json:"state"`
	}
	status, err := g.call(ctx, http.MethodGet, g.secretPath(id)+"/versions/latest", nil, &resp)
	if status == http.StatusNotFound {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("secret %q: get latest version: %w", id, err)
	}
	if resp.State != "ENABLED" {
		return false, fmt.Errorf("secret %q: latest version is not enabled (state %q)", id, resp.State)
	}
	return true, nil
}

// memoryLocked is what the store answers for name from memory at now: the
// value it holds until its refresh passes, or "not found" for GCPMissRetry
// after a miss. known is false when it must ask Secret Manager.
func (g *GCP) memoryLocked(name string, now time.Time) (sec Secret, ok, known bool) {
	e, held := g.held[name]
	missedAt, missed := g.missed[name]
	switch {
	case held && now.Before(e.due):
		return e.sec.clone(), true, true
	case !held && missed && now.Before(missedAt.Add(GCPMissRetry)):
		return Secret{}, false, true
	}
	return Secret{}, false, false
}

// claimLocked pushes back the next read of name's held value while one is in
// flight, so other lookups answer from memory meanwhile, and after a failure
// until GCPFailRetry has passed.
func (g *GCP) claimLocked(name string, now time.Time) {
	e := g.held[name]
	e.due = now.Add(GCPFailRetry)
	g.held[name] = e
}

// Refresh reads again each value it holds whose refresh has passed.
func (g *GCP) Refresh(ctx context.Context) {
	now := g.deps.now()
	g.mu.Lock()
	var due []string
	for name, e := range g.held {
		if !now.Before(e.due) {
			due = append(due, name)
			g.claimLocked(name, now)
		}
	}
	g.mu.Unlock()
	slices.Sort(due)
	for _, name := range due {
		if ctx.Err() != nil {
			return
		}
		id, _ := g.secretID(name)
		_, _, _ = g.read(ctx, name, id)
	}
}

// Watch reads the held values again as their refresh passes, until ctx is done,
// so a value rotates and a failure is reported even while nothing looks it up.
func (g *GCP) Watch(ctx context.Context) {
	t := time.NewTicker(MinRefresh)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			g.Refresh(ctx)
		}
	}
}

// read accesses name's latest version and records the outcome: the value, or
// that the secret isn't there. A failure leaves the held value alone and is
// reported, unless ctx was cancelled: a deadline is a stalled store. If a newer
// value was stored while the read was in flight, read leaves it and returns it.
func (g *GCP) read(ctx context.Context, name, id string) (Secret, bool, error) {
	g.mu.Lock()
	start := g.gen
	g.mu.Unlock()
	var resp struct {
		Name    string `json:"name"`
		Payload struct {
			Data       string `json:"data"`
			DataCrc32c string `json:"dataCrc32c"`
		} `json:"payload"`
	}
	status, err := g.call(ctx, http.MethodGet, g.secretPath(id)+"/versions/latest:access", nil, &resp)
	now := g.deps.now()
	if status == http.StatusNotFound {
		g.mu.Lock()
		if e, ok := g.held[name]; ok && e.gen > start {
			g.mu.Unlock()
			return e.sec.clone(), true, nil
		}
		delete(g.held, name)
		g.missed[name] = now
		g.queueLocked(nil)
		g.unlockAndReport()
		return Secret{}, false, nil
	}
	var val []byte
	if err == nil {
		val, err = decodePayload(resp.Payload.Data, resp.Payload.DataCrc32c)
	}
	var version string
	if err == nil {
		version, err = versionOf(resp.Name)
	}
	if err != nil {
		err = fmt.Errorf("secret %q: read latest version: %w", id, err)
		if !errors.Is(ctx.Err(), context.Canceled) {
			g.mu.Lock()
			g.queueLocked(err)
			g.unlockAndReport()
		}
		return Secret{}, false, err
	}
	val = bytes.TrimSuffix(val, []byte("\n"))

	g.mu.Lock()
	defer g.unlockAndReport()
	if e, ok := g.held[name]; ok && e.gen > start {
		g.queueLocked(nil)
		return e.sec.clone(), true, nil
	}
	updated := now
	// Secret Manager's accessor role can't read a version's create time: a
	// version's Updated is when this store first read it.
	if e, ok := g.held[name]; ok && e.sec.Version == version {
		updated = e.sec.Updated
	}
	sec := Secret{Value: val, Version: version, Updated: updated}
	g.storeLocked(name, sec, now)
	g.queueLocked(nil)
	return sec.clone(), true, nil
}

// storeLocked holds sec for name, read or written at now.
func (g *GCP) storeLocked(name string, sec Secret, now time.Time) {
	g.gen++
	g.held[name] = gcpEntry{sec: sec, due: now.Add(g.refresh), gen: g.gen}
	delete(g.missed, name)
}

// versionOf is the version number at the end of a version's resource name.
func versionOf(name string) (string, error) {
	_, v, ok := strings.Cut(name, "/versions/")
	if !ok || v == "" || strings.Contains(v, "/") {
		return "", errors.New("response names no version")
	}
	return v, nil
}

func (s Secret) clone() Secret {
	s.Value = bytes.Clone(s.Value)
	return s
}

// Put adds a version holding value to name's secret, creating the secret if it
// doesn't exist, and returns the new version's number. The store then holds
// value for name.
func (g *GCP) Put(ctx context.Context, name string, value []byte) (string, error) {
	if !g.writable {
		return "", errors.New("the store is not writable")
	}
	id, ok := g.secretID(name)
	if !ok {
		return "", fmt.Errorf("credential %q: a gcp store holds only names of letters, digits, - and _ whose secret id is at most %d characters", name, gcpMaxSecretID)
	}
	sum := strconv.FormatUint(uint64(crc32.Checksum(value, crc32cTable)), 10)
	body := map[string]any{"payload": map[string]string{
		"data": base64.StdEncoding.EncodeToString(value), "dataCrc32c": sum,
	}}
	var resp struct {
		Name string `json:"name"`
	}
	status, err := g.call(ctx, http.MethodPost, g.secretPath(id)+":addVersion", body, &resp)
	if status == http.StatusNotFound {
		create := map[string]any{"replication": map[string]any{"automatic": map[string]any{}}}
		q := "projects/" + url.PathEscape(g.project) + "/secrets?secretId=" + url.QueryEscape(id)
		// Another writer may create it first: that's as good.
		if st, err := g.call(ctx, http.MethodPost, q, create, nil); err != nil && st != http.StatusConflict {
			return "", fmt.Errorf("secret %q: create: %w", id, err)
		}
		_, err = g.call(ctx, http.MethodPost, g.secretPath(id)+":addVersion", body, &resp)
	}
	var version string
	if err == nil {
		version, err = versionOf(resp.Name)
	}
	if err != nil {
		return "", fmt.Errorf("secret %q: add version: %w", id, err)
	}
	now := g.deps.now()
	g.mu.Lock()
	g.storeLocked(name, Secret{Value: bytes.TrimSuffix(bytes.Clone(value), []byte("\n")), Version: version, Updated: now}, now)
	g.mu.Unlock()
	return version, nil
}

func (g *GCP) secretPath(id string) string {
	return "projects/" + url.PathEscape(g.project) + "/secrets/" + id
}

// gcpAPIError is Secret Manager's error body.
type gcpAPIError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// call sends a request to the API and decodes a 2xx answer into out. It returns
// the HTTP status, 0 when there was none, and an error for any other status.
// The error carries Google's status and message, never a request body.
func (g *GCP) call(ctx context.Context, method, rel string, in, out any) (int, error) {
	client, err := g.client(ctx)
	if err != nil {
		return 0, err
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.endpoint+rel, body)
	if err != nil {
		return 0, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			g.dropSource()
			code := re.ErrorCode
			if code == "" {
				code = "unknown"
			}
			return 0, fmt.Errorf("get an access token: %s", code)
		}
		// The cause alone: the caller's error already names the secret.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, gcpMaxResponse))
	if err != nil {
		return res.StatusCode, err
	}
	if res.StatusCode/100 != 2 {
		if res.StatusCode == http.StatusUnauthorized {
			g.dropSource()
		}
		var ae gcpAPIError
		if json.Unmarshal(data, &ae) == nil && ae.Error.Status != "" {
			return res.StatusCode, fmt.Errorf("%d %s: %s", res.StatusCode, ae.Error.Status, ae.Error.Message)
		}
		return res.StatusCode, fmt.Errorf("%d %s", res.StatusCode, http.StatusText(res.StatusCode))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return res.StatusCode, errors.New("undecodable response")
		}
	}
	return res.StatusCode, nil
}

// client returns an HTTP client that authenticates with the store's token
// source, building the source on first use and again when the cred changes.
// It reads the cred with srcMu released: a file store's lookup may run a
// command and report.
func (g *GCP) client(ctx context.Context) (*http.Client, error) {
	var data []byte
	if g.cred != "" {
		g.srcMu.Lock()
		credFn := g.credFn
		g.srcMu.Unlock()
		if credFn == nil {
			return nil, fmt.Errorf("cred %q: not bound to the file stores", g.cred)
		}
		var err error
		if data, err = credFn(ctx); err != nil {
			return nil, err
		}
	}
	g.srcMu.Lock()
	defer g.srcMu.Unlock()
	if g.src == nil || !bytes.Equal(data, g.srcCred) {
		src, err := g.newTokenSource(data)
		if err != nil {
			return nil, err
		}
		g.src, g.srcCred = src, data
	}
	base := g.transport
	if base == nil {
		base = http.DefaultTransport
	}
	return &http.Client{Transport: &oauth2.Transport{Source: g.src, Base: base}}, nil
}

// dropSource makes the next call build the token source again.
func (g *GCP) dropSource() {
	g.srcMu.Lock()
	g.src, g.srcCred = nil, nil
	g.srcMu.Unlock()
}

// gcpTokenSource loads a Google credentials JSON of an accepted type, or
// Application Default Credentials when data is nil, into a refreshing token
// source. Its errors never echo the JSON.
func gcpTokenSource(data []byte) (oauth2.TokenSource, error) {
	// Background: the token source outlives the request that built it.
	if data == nil {
		creds, err := google.FindDefaultCredentials(context.Background(), gcpScope)
		if err != nil {
			return nil, fmt.Errorf("Application Default Credentials: %w", err)
		}
		return creds.TokenSource, nil
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, errors.New("cred: not a Google credentials JSON")
	}
	t := google.CredentialsType(head.Type)
	if !slices.Contains(gcpCredentialTypes, t) {
		return nil, fmt.Errorf("cred: Google credentials type %q is not supported (want service_account, authorized_user, external_account or impersonated_service_account)", head.Type)
	}
	creds, err := google.CredentialsFromJSONWithType(context.Background(), data, t, gcpScope)
	if err != nil {
		return nil, errors.New("cred: invalid Google credentials JSON")
	}
	return oauth2.ReuseTokenSource(nil, creds.TokenSource), nil
}

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

// decodePayload decodes a version's data and checks its CRC32C when Secret
// Manager sent one.
func decodePayload(data, sum string) ([]byte, error) {
	val, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, errors.New("undecodable payload")
	}
	if sum != "" {
		want, err := strconv.ParseUint(sum, 10, 32)
		if err != nil || uint32(want) != crc32.Checksum(val, crc32cTable) {
			return nil, errors.New("payload checksum mismatch")
		}
	}
	return val, nil
}

// queueLocked queues a report: every failed read, so serve can count them, and
// nil at the first good read after one.
func (g *GCP) queueLocked(err error) {
	if err == nil && !g.failing {
		return
	}
	g.failing = err != nil
	g.queued = append(g.queued, err)
}

// unlockAndReport releases mu, first delivering the queued reports, in order,
// with mu released.
func (g *GCP) unlockAndReport() {
	if g.reporting {
		g.mu.Unlock()
		return
	}
	g.reporting = true
	for len(g.queued) > 0 {
		err := g.queued[0]
		g.queued = g.queued[1:]
		g.mu.Unlock()
		g.deps.report(g.name, err)
		g.mu.Lock()
	}
	g.reporting = false
	g.mu.Unlock()
}
