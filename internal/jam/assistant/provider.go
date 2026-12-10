package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/aethons-tools/cove/internal/jam/assistantspec"
)

// The provider-env keys the providers read, as Claude Code names them.
const (
	envVertexRegion  = "CLOUD_ML_REGION"
	envVertexProject = "ANTHROPIC_VERTEX_PROJECT_ID"
	envBedrockRegion = "AWS_REGION"
)

// maxAnswer bounds the response body read.
const maxAnswer = 1 << 20

// message is the Messages API's request body; Model is in the URL on Vertex
// and Bedrock, which take AnthropicVersion in the body instead.
type message struct {
	Model            string        `json:"model,omitempty"`
	AnthropicVersion string        `json:"anthropic_version,omitempty"`
	MaxTokens        int           `json:"max_tokens"`
	System           []systemBlock `json:"system"`
	Messages         []userMessage `json:"messages"`
}

type systemBlock struct {
	Type         string            `json:"type"`
	Text         string            `json:"text"`
	CacheControl map[string]string `json:"cache_control"`
}

type userMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// answer is the part of a Messages API response a call reads.
type answer struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
	Usage      Usage  `json:"usage"`
}

// ask sends req to spec's model and returns the answer's text and usage
// (usage also when the answer is refused or cut off). Errors name the
// failure, never a credential or a body.
func (c *Client) ask(ctx context.Context, spec assistantspec.Spec, req Request) (string, Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, spec.Timeout(req.Duty))
	defer cancel()
	cred, err := c.Creds.Resolve(spec.Principal.Credential)
	if err != nil {
		return "", Usage{}, fmt.Errorf("credential %q did not resolve", spec.Principal.Credential)
	}
	hreq, err := c.request(ctx, spec, req, cred)
	if err != nil {
		return "", Usage{}, err
	}
	resp, err := c.http().Do(hreq)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", Usage{}, fmt.Errorf("timed out after %s", spec.Timeout(req.Duty))
		}
		if errors.Is(err, context.Canceled) {
			return "", Usage{}, errors.New("canceled")
		}
		if uerr, ok := errors.AsType[*url.Error](err); ok {
			err = uerr.Err // the URL is the provider's; its error is enough
		}
		return "", Usage{}, fmt.Errorf("transport: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		if ctx.Err() != nil {
			return "", Usage{}, fmt.Errorf("timed out after %s", spec.Timeout(req.Duty))
		}
		return "", Usage{}, errors.New("transport: reading the answer failed")
	}
	if resp.StatusCode/100 != 2 {
		return "", Usage{}, providerError(resp.StatusCode, body)
	}
	var a answer
	if json.Unmarshal(body, &a) != nil {
		return "", Usage{}, errors.New("unparseable answer")
	}
	if a.StopReason == "refusal" || a.StopReason == "max_tokens" {
		return "", a.Usage, fmt.Errorf("no answer (stop reason %s)", a.StopReason)
	}
	var text strings.Builder
	for _, b := range a.Content {
		if b.Type == "text" {
			text.WriteString(b.Text)
		}
	}
	return text.String(), a.Usage, nil
}

// providerError is a non-2xx answer as an error: the status and the error
// type the provider names, never its message (which can quote the request).
func providerError(status int, body []byte) error {
	var e struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Type != "" {
		return fmt.Errorf("provider answered HTTP %d (%s)", status, e.Error.Type)
	}
	return fmt.Errorf("provider answered HTTP %d", status)
}

// request builds req's HTTP request on spec's provider, authenticated with
// cred.
func (c *Client) request(ctx context.Context, spec assistantspec.Spec, req Request, cred string) (*http.Request, error) {
	max := req.MaxTokens
	if max <= 0 {
		max = defaultMaxTokens
	}
	m := message{MaxTokens: max,
		System:   []systemBlock{{Type: "text", Text: req.Instruction, CacheControl: map[string]string{"type": "ephemeral"}}},
		Messages: []userMessage{{Role: "user", Content: req.Input}}}
	env := spec.ProviderEnv
	var base, path string
	header := http.Header{"Content-Type": {"application/json"}}
	switch spec.Provider {
	case "anthropic":
		m.Model = spec.Model.ID
		base, path = "https://api.anthropic.com", "/v1/messages"
		header.Set("anthropic-version", "2023-06-01")
		if strings.HasPrefix(cred, "sk-ant-oat") { // a subscription OAuth token
			header.Set("Authorization", "Bearer "+cred)
			header.Set("anthropic-beta", "oauth-2025-04-20")
		} else {
			header.Set("x-api-key", cred)
		}
	case "vertex":
		region, project := env[envVertexRegion], env[envVertexProject]
		if region == "" || project == "" {
			return nil, fmt.Errorf("provider-env needs %s and %s for vertex", envVertexRegion, envVertexProject)
		}
		m.AnthropicVersion = "vertex-2023-10-16"
		base = "https://" + region + "-aiplatform.googleapis.com"
		if region == "global" {
			base = "https://aiplatform.googleapis.com"
		}
		path = "/v1/projects/" + url.PathEscape(project) + "/locations/" + url.PathEscape(region) +
			"/publishers/anthropic/models/" + url.PathEscape(spec.Model.ID) + ":rawPredict"
		header.Set("Authorization", "Bearer "+cred) // a GCP access token (a gcp-exchange credential)
	case "bedrock":
		region := env[envBedrockRegion]
		if region == "" {
			return nil, fmt.Errorf("provider-env needs %s for bedrock", envBedrockRegion)
		}
		m.AnthropicVersion = "bedrock-2023-05-31"
		base, path = "https://bedrock-runtime."+region+".amazonaws.com", "/model/"+url.PathEscape(spec.Model.ID)+"/invoke"
		header.Set("Authorization", "Bearer "+cred) // a Bedrock API key
	default:
		return nil, fmt.Errorf("provider %q is not supported", spec.Provider)
	}
	if c.BaseURL != "" {
		base = strings.TrimSuffix(c.BaseURL, "/")
	}
	body, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("building the request failed")
	}
	hreq.Header = header
	return hreq, nil
}
