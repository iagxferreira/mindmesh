// Package client calls the Mindmesh HTTP API from Go, never from a browser.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mindmesh.local/shared/api"
)

const (
	maxResponseBytes = 1 << 20
	// maxInboxBytes fits 100 requests at their maximum length, with every
	// character JSON-escaped.
	maxInboxBytes = 12 << 20
)

// Client is immutable after construction. The caller owns session token storage.
type Client struct {
	base *url.URL
	http *http.Client
}

// APIError contains a stable, safe server error. It never includes response bodies.
type APIError struct {
	Status int
	Detail api.ErrorDetail
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Mindmesh API error (%d): %s", e.Status, e.Detail.Code)
}

// New validates a user-selected server. HTTP is restricted to literal loopback
// addresses/localhost for development; production HTTPS uses normal TLS checks.
// Redirects are never followed, preventing credential forwarding to another host.
func New(serverURL string) (*Client, error) {
	base, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil || base.Hostname() == "" || base.User != nil ||
		base.RawQuery != "" || base.Fragment != "" || base.Opaque != "" {
		return nil, errors.New("enter a valid server URL without credentials, query, or fragment")
	}
	if base.Scheme != "https" {
		ip := net.ParseIP(base.Hostname())
		loopback := strings.EqualFold(base.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
		if base.Scheme != "http" || !loopback {
			return nil, errors.New("HTTPS is required except for loopback development servers")
		}
	}
	base.Path = strings.TrimRight(base.Path, "/")
	return &Client{
		base: base,
		http: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (c *Client) Register(ctx context.Context, input api.RegisterRequest) (api.AuthResponse, error) {
	var result api.AuthResponse
	err := c.do(ctx, http.MethodPost, "/v1/auth/register", http.StatusCreated, "", input, &result)
	if err != nil {
		return api.AuthResponse{}, err
	}
	return result, err
}

func (c *Client) Login(ctx context.Context, input api.LoginRequest) (api.AuthResponse, error) {
	var result api.AuthResponse
	err := c.do(ctx, http.MethodPost, "/v1/auth/login", http.StatusOK, "", input, &result)
	if err != nil {
		return api.AuthResponse{}, err
	}
	return result, err
}

func (c *Client) Session(ctx context.Context, token string) (api.Session, error) {
	var result api.Session
	err := c.do(ctx, http.MethodGet, "/v1/auth/session", http.StatusOK, token, nil, &result)
	if err != nil {
		return api.Session{}, err
	}
	return result, err
}

func (c *Client) Logout(ctx context.Context, token string) error {
	return c.do(ctx, http.MethodPost, "/v1/auth/logout", http.StatusNoContent, token, nil, nil)
}

func (c *Client) Inbox(ctx context.Context, token string) (api.InboxResponse, error) {
	var result api.InboxResponse
	err := c.do(ctx, http.MethodGet, "/v1/fast-track/requests", http.StatusOK, token, nil, &result)
	if err != nil {
		return api.InboxResponse{}, err
	}
	return result, err
}

func (c *Client) Health(ctx context.Context) error {
	var result api.HealthResponse
	return c.do(ctx, http.MethodGet, "/healthz", http.StatusOK, "", nil, &result)
}

func (c *Client) do(ctx context.Context, method, path string, expectedStatus int, token string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return errors.New("cannot encode request")
		}
		body = bytes.NewReader(data)
	}
	target := *c.base
	target.Path = c.base.Path + path
	target.RawPath = ""
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return errors.New("cannot create request")
	}
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach Mindmesh server: %w", err)
	}
	defer res.Body.Close()
	limit := maxResponseBytes
	if method == http.MethodGet && path == requestsPath {
		limit = maxInboxBytes
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err != nil {
		return errors.New("cannot read server response")
	}
	if len(data) > limit {
		return errors.New("server response exceeds size limit")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var problem api.ErrorResponse
		if json.Unmarshal(data, &problem) != nil || problem.Error.Code == "" {
			problem.Error = api.ErrorDetail{Code: "UNEXPECTED_RESPONSE", Message: "The server returned an unexpected response."}
		}
		return &APIError{Status: res.StatusCode, Detail: problem.Error}
	}
	if res.StatusCode != expectedStatus {
		return errors.New("server returned an unexpected success status")
	}
	if output == nil {
		if len(data) != 0 {
			return errors.New("server returned an unexpected response body")
		}
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errors.New("server returned an unexpected content type")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return errors.New("server returned invalid JSON")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("server returned multiple or invalid JSON values")
	}
	return validateResponse(output)
}
