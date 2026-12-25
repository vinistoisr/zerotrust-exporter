// Package cloudflare is a small read-only client for the Cloudflare REST and
// GraphQL APIs. It handles authentication, retries, rate limits and pagination.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultBaseURL is the public Cloudflare API.
	DefaultBaseURL = "https://api.cloudflare.com/client/v4"

	maxAttempts   = 3
	maxConcurrent = 4
	maxPages      = 1000
	maxBody       = 64 << 20
	// A 429 blocks every call for up to five minutes, so waiting inside a
	// request only makes sense for short pauses.
	maxInlineWait = 10 * time.Second
)

// Client talks to one Cloudflare account.
type Client struct {
	AccountID string
	*conn
}

// conn is shared by the clients of every account, because Cloudflare's rate
// limits apply to the token, not the account.
type conn struct {
	BaseURL string

	token string
	http  *http.Client
	slots chan struct{}

	calls, errs, limited atomic.Int64

	mu         sync.Mutex
	pauseUntil time.Time
	backoff    time.Duration // first retry delay, shortened in tests
}

// New creates a client. baseURL may be empty for the public API.
func New(token, accountID, baseURL, userAgent string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{AccountID: accountID, conn: &conn{
		BaseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second, Transport: agent{userAgent}},
		slots:   make(chan struct{}, maxConcurrent),
		backoff: time.Second,
	}}
}

// ForAccount returns a client for another account that uses the same token.
func (c *Client) ForAccount(id string) *Client { return &Client{AccountID: id, conn: c.conn} }

type agent struct{ name string }

func (a agent) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", a.name)
	return http.DefaultTransport.RoundTrip(r)
}

// Stats returns total calls, failed calls and rate-limited calls.
func (c *conn) Stats() (calls, errs, limited int64) {
	return c.calls.Load(), c.errs.Load(), c.limited.Load()
}

// APIError is an error reported by Cloudflare.
type APIError struct {
	Status  int
	Message string
	Denied  bool // the token lacks permission
	// Unavailable means the account's plan does not include the data, so no
	// permission would help.
	Unavailable bool
}

func (e *APIError) Error() string {
	if e.Status == 0 || e.Status == http.StatusOK {
		return "cloudflare: " + e.Message
	}
	return fmt.Sprintf("cloudflare: HTTP %d: %s", e.Status, e.Message)
}

// IsDenied reports whether err means the token lacks permission.
func IsDenied(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Denied
}

// IsUnavailable reports whether err means the account does not have the feature.
func IsUnavailable(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Unavailable
}

// IsBadRequest reports whether Cloudflare rejected the request's parameters.
func IsBadRequest(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == http.StatusBadRequest
}

type callCountKey struct{}

// CountCalls returns a context that counts the API calls made with it.
func CountCalls(ctx context.Context) (context.Context, *atomic.Int64) {
	n := new(atomic.Int64)
	return context.WithValue(ctx, callCountKey{}, n), n
}

type message struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ResultInfo is Cloudflare's pagination block.
type ResultInfo struct {
	Page       int    `json:"page"`
	PerPage    int    `json:"per_page"`
	TotalCount int    `json:"total_count"`
	TotalPages int    `json:"total_pages"`
	Cursor     string `json:"cursor"`
}

func (r *ResultInfo) pages() int {
	switch {
	case r == nil:
		return 1
	case r.TotalPages > 0:
		return r.TotalPages
	case r.PerPage > 0:
		return (r.TotalCount + r.PerPage - 1) / r.PerPage
	}
	return 1
}

type envelope struct {
	Success    bool            `json:"success"`
	Errors     []message       `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo *ResultInfo     `json:"result_info"`
}

// Account expands a path below /accounts/{account_id}.
func (c *Client) Account(path string) string {
	return "/accounts/" + url.PathEscape(c.AccountID) + "/" + path
}

// Get fetches a REST path and decodes its result into out.
func (c *Client) Get(ctx context.Context, path string, q url.Values, out any) (*ResultInfo, error) {
	u := c.BaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	body, status, err := c.do(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		c.errs.Add(1)
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if !env.Success {
		c.errs.Add(1)
		return nil, &APIError{Status: status, Message: joinMessages(env.Errors, "request was not successful")}
	}
	if len(env.Result) > 0 && !bytes.Equal(env.Result, []byte("null")) {
		if err := json.Unmarshal(env.Result, out); err != nil {
			c.errs.Add(1)
			return nil, fmt.Errorf("decode %s result: %w", path, err)
		}
	}
	return env.ResultInfo, nil
}

// ListPages fetches every page of a page-numbered endpoint.
func ListPages[T any](ctx context.Context, c *Client, path string, q url.Values, perPage int) ([]T, error) {
	var all []T
	for page := 1; page <= maxPages; page++ {
		pq := cloneQuery(q)
		pq.Set("page", strconv.Itoa(page))
		pq.Set("per_page", strconv.Itoa(perPage))
		var batch []T
		info, err := c.Get(ctx, path, pq, &batch)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) == 0 || page >= info.pages() {
			return all, nil
		}
	}
	return nil, fmt.Errorf("%s: more than %d pages", path, maxPages)
}

// ListCursor fetches every page of a cursor-paginated endpoint.
func ListCursor[T any](ctx context.Context, c *Client, path string, q url.Values, perPage int) ([]T, error) {
	var all []T
	cursor := ""
	for page := 1; page <= maxPages; page++ {
		pq := cloneQuery(q)
		pq.Set("per_page", strconv.Itoa(perPage))
		if cursor != "" {
			pq.Set("cursor", cursor)
		}
		var batch []T
		info, err := c.Get(ctx, path, pq, &batch)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) == 0 || info == nil || info.Cursor == "" || info.Cursor == cursor {
			return all, nil
		}
		cursor = info.Cursor
	}
	return nil, fmt.Errorf("%s: more than %d pages", path, maxPages)
}

func cloneQuery(q url.Values) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// GraphQL runs a query and decodes viewer.accounts[0] into out.
func (c *Client) GraphQL(ctx context.Context, query string, vars map[string]any, out any) error {
	payload, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	body, _, err := c.do(ctx, http.MethodPost, c.BaseURL+"/graphql", payload)
	if err != nil {
		return err
	}
	var resp struct {
		Data struct {
			Viewer struct {
				Accounts []json.RawMessage `json:"accounts"`
			} `json:"viewer"`
		} `json:"data"`
		Errors []struct {
			Message    string `json:"message"`
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		c.errs.Add(1)
		return fmt.Errorf("decode GraphQL response: %w", err)
	}
	if len(resp.Errors) > 0 {
		c.errs.Add(1)
		e := &APIError{}
		var msgs []string
		for _, m := range resp.Errors {
			msgs = append(msgs, m.Message)
			low := strings.ToLower(m.Message)
			switch {
			case strings.Contains(low, "does not have access to the path"):
				e.Unavailable = true
			case m.Extensions.Code == "authz", strings.Contains(low, "not authorized"):
				e.Denied = true
			}
		}
		e.Message = strings.Join(msgs, "; ")
		return e
	}
	if len(resp.Data.Viewer.Accounts) == 0 {
		return &APIError{Message: "GraphQL returned no data for this account", Denied: true}
	}
	return json.Unmarshal(resp.Data.Viewer.Accounts[0], out)
}

// do sends a request, retrying temporary failures. A non-2xx response is
// returned as an *APIError.
func (c *conn) do(ctx context.Context, method, u string, payload []byte) ([]byte, int, error) {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}

	var last error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, c.backoff<<(attempt-1)); err != nil {
				return nil, 0, last
			}
		}
		if err := c.waitForPause(ctx); err != nil {
			return nil, 0, err
		}
		body, status, retryAfter, err := c.once(ctx, method, u, payload)
		if err == nil && status >= 200 && status < 300 {
			return body, status, nil
		}
		c.errs.Add(1)
		if err != nil {
			last = scrub(err)
			if ctx.Err() != nil {
				return nil, 0, last
			}
			continue
		}
		var env envelope
		_ = json.Unmarshal(body, &env)
		apiErr := &APIError{Status: status, Message: joinMessages(env.Errors, http.StatusText(status)),
			Denied: status == http.StatusUnauthorized || status == http.StatusForbidden}
		last = apiErr
		switch {
		case status == http.StatusTooManyRequests:
			c.limited.Add(1)
			c.pause(retryAfter)
		case status >= 500:
		default:
			return nil, status, apiErr
		}
	}
	return nil, 0, last
}

func (c *conn) once(ctx context.Context, method, u string, payload []byte) ([]byte, int, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.calls.Add(1)
	if n, ok := ctx.Value(callCountKey{}).(*atomic.Int64); ok {
		n.Add(1)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, 0, 0, err
	}
	secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	return body, resp.StatusCode, time.Duration(secs) * time.Second, nil
}

// scrub drops the URL from transport errors, which would otherwise put the
// account ID in logs and on the status page.
func scrub(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("request failed: %w", ue.Err)
	}
	return err
}

func (c *conn) pause(d time.Duration) {
	if d <= 0 {
		d = c.backoff
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := time.Now().Add(d); t.After(c.pauseUntil) {
		c.pauseUntil = t
	}
}

func (c *conn) waitForPause(ctx context.Context) error {
	c.mu.Lock()
	wait := time.Until(c.pauseUntil)
	c.mu.Unlock()
	if wait > maxInlineWait {
		return &APIError{Status: http.StatusTooManyRequests,
			Message: fmt.Sprintf("rate limited, waiting %s before calling the API again", wait.Round(time.Second))}
	}
	return sleep(ctx, wait)
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func joinMessages(ms []message, fallback string) string {
	var out []string
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%s (code %d)", m.Message, m.Code))
	}
	if len(out) == 0 {
		return fallback
	}
	return strings.Join(out, "; ")
}
