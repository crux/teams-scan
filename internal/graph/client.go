// Package graph is a thin Microsoft Graph REST client: auth header,
// retry on 401 (one silent refresh) and on 429/503 (Retry-After).
package graph

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

const base = "https://graph.microsoft.com/v1.0"

type TokenSource interface {
	Token() (string, error)
}

type Client struct {
	Auth TokenSource
	// BodyPreference, when set, is sent as the Prefer header's
	// outlook.body-content-type. Unused for Teams (chat bodies are HTML,
	// stripped in the render layer).
	BodyPreference string
}

func New(auth TokenSource) *Client {
	return &Client{Auth: auth}
}

// invalidate drops the cached access token if the token source supports
// it, so the next request refreshes the token.
func (c *Client) invalidate() {
	if inv, ok := c.Auth.(interface{ Invalidate() }); ok {
		inv.Invalidate()
	}
}

// GetRaw fetches base+path (or an absolute URL, e.g. an @odata.nextLink)
// and returns the response body bytes.
func (c *Client) GetRaw(path string) ([]byte, error) {
	url := path
	if len(path) > 0 && path[0] == '/' {
		url = base + path
	}
	for attempt := 0; ; attempt++ {
		tok, err := c.Auth.Token()
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if c.BodyPreference != "" {
			req.Header.Set("Prefer", `outlook.body-content-type="`+c.BodyPreference+`"`)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		switch {
		case resp.StatusCode == http.StatusOK:
			return body, nil
		case (resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusServiceUnavailable) && attempt < 5:
			wait := 5 * time.Second
			if s := resp.Header.Get("Retry-After"); s != "" {
				if n, err := strconv.Atoi(s); err == nil {
					wait = time.Duration(n) * time.Second
				}
			}
			time.Sleep(wait)
		case resp.StatusCode == http.StatusUnauthorized && attempt == 0:
			c.invalidate() // force a refresh; a refused refresh means login required
			continue
		default:
			return nil, fmt.Errorf("GET %s: HTTP %d: %s", path, resp.StatusCode, truncate(body, 300))
		}
	}
}

// GetJSON fetches like GetRaw and decodes the JSON response into v.
func (c *Client) GetJSON(path string, v any) error {
	body, err := c.GetRaw(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

// PostJSON POSTs a JSON body to base+path and decodes the response into v.
// Same retry/backoff policy as GetRaw.
func (c *Client) PostJSON(path string, in, v any) error {
	url := path
	if len(path) > 0 && path[0] == '/' {
		url = base + path
	}
	payload, err := json.Marshal(in)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		tok, err := c.Auth.Token()
		if err != nil {
			return err
		}
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			if v == nil {
				return nil
			}
			return json.Unmarshal(body, v)
		case (resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusServiceUnavailable) && attempt < 5:
			wait := 5 * time.Second
			if s := resp.Header.Get("Retry-After"); s != "" {
				if n, err := strconv.Atoi(s); err == nil {
					wait = time.Duration(n) * time.Second
				}
			}
			time.Sleep(wait)
		case resp.StatusCode == http.StatusUnauthorized && attempt == 0:
			c.invalidate() // force a refresh; a refused refresh means login required
			continue
		default:
			return fmt.Errorf("POST %s: HTTP %d: %s", path, resp.StatusCode, truncate(body, 300))
		}
	}
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "..."
	}
	return string(b)
}

// --- typed helpers for the resources the CLI uses ---

type User struct {
	DisplayName       string `json:"displayName"`
	UserPrincipalName string `json:"userPrincipalName"`
}

func (c *Client) Me() (*User, error) {
	u := &User{}
	err := c.GetJSON("/me?$select=displayName,userPrincipalName", u)
	return u, err
}
