package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"

	"golang.org/x/net/http2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

func TestSquawksMuxRouting(t *testing.T) {
	squawksH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "squawks")
	})
	escH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "escalate")
	})
	turnEndH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "turn-end")
	})
	alarmH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "alarms")
	})
	exposureH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "exposures")
	})
	broker := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "broker")
	})
	reportH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "report")
	})
	missionH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "mission")
	})
	focusH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "focus")
	})
	mux := squawksMux(squawksH, escH, turnEndH, alarmH, exposureH, reportH, missionH, focusH, broker)

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/squawks", "squawks"},
		{"/squawks/targets", "squawks"},
		{"/squawks/commit", "squawks"},
		{"/squawks/call-in", "squawks"},
		{"/squawks/leave", "squawks"},
		{"/squawks/ask", "squawks"},
		{"/squawks/ask/amend", "squawks"},
		{"/squawks/ask/withdraw", "squawks"},
		{"/squawks/asks", "squawks"},
		{"/squawks/uploads", "squawks"},
		{"/squawks/blobs/blb_x", "squawks"},
		{"/squawks/boards", "squawks"},
		{"/squawks/boards/brd_x/elements", "squawks"},
		{"/squawks/boards/brd_x/apply", "squawks"},
		{"/squawks/boards/brd_x/snapshot.png", "squawks"},
		{"/squawks/boardsx", "broker"},
		{"/escalate", "escalate"},
		{"/end", "turn-end"},
		{"/idle", "turn-end"},
		{"/mute", "turn-end"},
		{"/kept", "turn-end"},
		{"/end/extra", "broker"},
		{"/alarms", "alarms"},
		{"/report", "report"},
		{"/mission", "mission"},
		{"/focus", "focus"},
		{"/focus/extra", "broker"},
		{"/alarms/pr-watch", "alarms"},
		{"/alarmsx", "broker"},
		{"/exposures", "exposures"},
		{"/exposures/web", "exposures"},
		{"/exposuresx", "broker"},
		{"/", "broker"},
		{"/git/some/repo", "broker"},
		{"/squawks/extra", "broker"},  // exact-match only, not a prefix route
		{"/escalate/extra", "broker"}, // exact-match only, not a prefix route
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if got := rec.Body.String(); got != tc.want {
			t.Errorf("path %q: body = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// selfSignedCert returns a TLS cert for "localhost"/127.0.0.1 and a pool trusting it.
func selfSignedCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

func TestServeMuxRoutesGRPCAndHTTP(t *testing.T) {
	cert, pool := selfSignedCert(t)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := lis.Addr().String()

	gs := grpc.NewServer()
	healthpb.RegisterHealthServer(gs, health.NewServer())

	const brokerBody = "hello-from-broker"
	httpHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, brokerBody)
	})

	tlsCfg := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2", "http/1.1"}}
	go func() { _ = serveMux(lis, tlsCfg, grpcMux(gs, httpHandler)) }()
	t.Cleanup(func() { _ = lis.Close(); gs.Stop() })

	// give the mux a moment to start serving
	time.Sleep(100 * time.Millisecond)

	// (a) gRPC over TLS reaches the gRPC server.
	cc, err := grpc.NewClient(addr, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: pool, ServerName: "localhost"})))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resp, err := healthpb.NewHealthClient(cc).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("grpc health check: %v", err)
	}
	if resp.Status != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("health status = %v, want SERVING", resp.Status)
	}

	// (b) HTTPS reaches the broker handler.
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "localhost"}}}
	hr, err := client.Get("https://" + addr + "/")
	if err != nil {
		t.Fatalf("http get: %v", err)
	}
	defer hr.Body.Close()
	body, _ := io.ReadAll(hr.Body)
	if string(body) != brokerBody {
		t.Fatalf("broker body = %q, want %q", body, brokerBody)
	}

	// (c) HTTP/2 reaches the broker handler (regression guard: the mux must serve h2 to the broker).
	h2client := &http.Client{Transport: &http2.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "localhost"}}}
	hr2, err := h2client.Get("https://" + addr + "/")
	if err != nil {
		t.Fatalf("http2 broker get: %v", err)
	}
	defer hr2.Body.Close()
	if hr2.ProtoMajor != 2 {
		t.Fatalf("broker response proto = %d, want 2 (h2)", hr2.ProtoMajor)
	}
	b2, _ := io.ReadAll(hr2.Body)
	if string(b2) != brokerBody {
		t.Fatalf("h2 broker body = %q, want %q", b2, brokerBody)
	}
}

// coveHTTPHandler mounts /squawks (and /escalate) whenever Jam has an
// intercom log, and leaves the broker alone when it has none.
func TestCoveHTTPHandlerMountsSquawksWithLog(t *testing.T) {
	st := jam.NewMemStore()
	chlog := intercom.NewMemLog(nil)
	msg := &messaging{ic: jam.NewIntercom(st, func(ident.ID) (ident.ID, bool) { return "", false }, chlog, nil, nil), log: chlog}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sup := jam.NewSupervisor(st, placeholderLauncher{}, "h", time.Minute, 30*time.Second, time.Now, log)
	broker := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })

	get := func(h http.Handler, path string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}
	for _, tc := range []struct {
		name    string
		msg     *messaging
		mounted bool
	}{
		{"log", msg, true},
		{"no log", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := coveHTTPHandler(broker, st, sup, tc.msg, nil, nil, log)
			for _, p := range []string{"/squawks", "/squawks/observe/sessions", "/squawks/books/map", "/escalate", "/mission", "/focus"} {
				if got := get(h, p) != http.StatusTeapot; got != tc.mounted {
					t.Fatalf("%s mounted = %v, want %v", p, got, tc.mounted)
				}
			}
			if get(h, "/anthropic/v1/messages") != http.StatusTeapot {
				t.Fatal("other paths must still reach the broker")
			}
			// /connector is always mounted (401 without an identity), whatever the intercom.
			if got := get(h, "/connector"); got != http.StatusUnauthorized {
				t.Fatalf("/connector = %d, want 401 (mounted ahead of the broker)", got)
			}
			if got := get(h, "/context"); got != http.StatusUnauthorized {
				t.Fatalf("/context = %d, want 401 (mounted ahead of the broker)", got)
			}
		})
	}
}

func TestWithMetricsRoutesOnlyExactPath(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(299) })
	metrics := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(298) })
	h := withMetrics(next, metrics)
	for path, want := range map[string]int{"/metrics": 298, "/metrics/x": 299, "/anthropic/v1/messages": 299} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("%s → %d, want %d", path, rec.Code, want)
		}
	}
	// Without metrics every path, /metrics included, reaches next.
	h = withMetrics(next, nil)
	for _, path := range []string{"/metrics", "/metrics/x", "/anthropic/v1/messages"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 299 {
			t.Errorf("nil metrics: %s → %d, want 299 (next)", path, rec.Code)
		}
	}
}
