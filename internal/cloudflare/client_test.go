package cloudflare

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New("secret-token", "acct", srv.URL, "test")
	c.backoff = time.Millisecond
	return c
}

func TestListPagesReadsEveryPage(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "1":
			w.Write([]byte(`{"success":true,"result":[1,2],"result_info":{"per_page":2,"total_count":3}}`))
		case "2":
			w.Write([]byte(`{"success":true,"result":[3],"result_info":{"per_page":2,"total_count":3}}`))
		default:
			t.Errorf("unexpected page %s", r.URL)
		}
	})
	got, err := ListPages[int](context.Background(), c, "/x", nil, 2)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestListPagesStopsWithoutPagingInfo(t *testing.T) {
	n := 0
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.Write([]byte(`{"success":true,"result":[1]}`))
	})
	if _, err := ListPages[int](context.Background(), c, "/x", nil, 2); err != nil || n != 1 {
		t.Fatalf("made %d calls, err %v", n, err)
	}
}

func TestRetriesTemporaryFailures(t *testing.T) {
	n := 0
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		n++
		if n == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"success":true,"result":7}`))
	})
	var v int
	if _, err := c.Get(context.Background(), "/x", nil, &v); err != nil || v != 7 {
		t.Fatalf("got %d, %v", v, err)
	}
}

func TestLongRateLimitFailsFastForEveryCall(t *testing.T) {
	n := 0
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	start := time.Now()
	for range 3 {
		if _, err := c.Get(context.Background(), "/x", nil, nil); err == nil || IsDenied(err) {
			t.Fatalf("want a rate limit error, got %v", err)
		}
	}
	if n != 1 || time.Since(start) > 5*time.Second {
		t.Fatalf("made %d calls in %s, want 1 and no waiting", n, time.Since(start))
	}
	if _, _, limited := c.Stats(); limited != 1 {
		t.Fatalf("limited = %d", limited)
	}
}

func TestPermissionErrors(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/graphql" {
			w.Write([]byte(`{"data":null,"errors":[{"message":"nope","extensions":{"code":"authz"}}]}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
	})
	if _, err := c.Get(context.Background(), "/x", nil, nil); !IsDenied(err) {
		t.Errorf("REST: %v", err)
	}
	if err := c.GraphQL(context.Background(), "q", nil, nil); !IsDenied(err) {
		t.Errorf("GraphQL: %v", err)
	}
}

func TestErrorsNeverContainSecrets(t *testing.T) {
	c := New("secret-token", "secret-account", "http://127.0.0.1:1", "test")
	c.backoff = time.Millisecond
	_, err := c.Get(context.Background(), c.Account("x"), nil, nil)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("error leaks details: %v", err)
	}
}
