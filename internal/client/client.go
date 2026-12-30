// Package client provides a thin, zero-dependency HTTP client for talking to a remote
// hosted OpenBooks REST server (--server / BOOKS_SERVER + Bearer token).
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/errfmt"
)

// Client calls a remote OpenBooks /v1 REST API using a scoped Bearer token.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New creates a remote OpenBooks HTTP client.
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// WhoAmI fetches the authenticated Actor, Role, API Pack, and Entity Scope from /v1/whoami.
func (c *Client) WhoAmI(ctx context.Context) (auth.Actor, error) {
	var actor auth.Actor
	if err := c.DoJSON(ctx, http.MethodGet, "/v1/whoami", nil, nil, &actor); err != nil {
		return auth.Actor{}, err
	}
	return actor, nil
}

// DoJSON sends an authenticated JSON HTTP request and maps RFC 9457 Problem Details
// back into exact OpenBooks semantic exit codes (errfmt.CodedError).
func (c *Client) DoJSON(ctx context.Context, method, path string, headers map[string]string, reqBody, respOut any) error {
	var rdr io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return errfmt.New(errfmt.ExitRetryable, "network_error", err.Error(), "Check --server URL and network connectivity.", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return decodeProblemError(resp.StatusCode, raw)
	}
	if respOut != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, respOut); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func decodeProblemError(status int, raw []byte) error {
	var prob struct {
		Type   string `json:"type"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(raw, &prob)

	code := strings.TrimPrefix(prob.Type, "urn:openbooks:error:")
	if code == "" {
		code = fmt.Sprintf("http_%d", status)
	}
	detail := prob.Detail
	if detail == "" {
		detail = strings.TrimSpace(string(raw))
	}
	hint := ""
	if len(prob.Errors) > 0 {
		hint = prob.Errors[0].Message
	}

	exit := errfmt.ExitGeneral
	switch status {
	case http.StatusBadRequest:
		exit = errfmt.ExitUsage
	case http.StatusUnauthorized:
		exit = errfmt.ExitAuthRequired
	case http.StatusForbidden:
		exit = errfmt.ExitForbidden
	case http.StatusNotFound:
		exit = errfmt.ExitNotFound
	case http.StatusTooManyRequests:
		exit = errfmt.ExitRateLimited
	case http.StatusServiceUnavailable, http.StatusBadGateway, http.StatusGatewayTimeout:
		exit = errfmt.ExitRetryable
	case http.StatusConflict, http.StatusUnprocessableEntity:
		exit = errfmt.ExitInvariantViolation
	}
	return errfmt.New(exit, code, detail, hint, nil)
}
