package codehost

import (
	"bytes"
	"context"
	"net/http"
	"strings"
)

// send issues a REST call with header and returns the status, headers,
// body and any transport error.
func send(ctx context.Context, httpc *http.Client, method, u string, payload []byte, header http.Header) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil, err
	}
	for k, vs := range header {
		req.Header[k] = vs
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw := new(bytes.Buffer)
	_, _ = raw.ReadFrom(resp.Body)
	return resp.StatusCode, resp.Header, raw.Bytes(), nil
}

// bodyText is an error body for a message: trimmed, with token redacted
// should a proxy have echoed the request.
func bodyText(raw []byte, token string) string {
	text := strings.TrimSpace(string(raw))
	if token == "" {
		return text // the clients refuse an empty token; never ReplaceAll("")
	}
	return strings.ReplaceAll(text, token, "[redacted]")
}
