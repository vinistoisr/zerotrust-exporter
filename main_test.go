package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/collect"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/fakecf"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/web"
)

func TestCheckInDemoMode(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"check", "-demo"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestFindsTheAccount(t *testing.T) {
	srv := httptest.NewServer(fakecf.New("k"))
	defer srv.Close()
	t.Setenv("API_KEY", "k")
	t.Setenv("CLOUDFLARE_API_URL", srv.URL)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"check"}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestSeveralAccounts(t *testing.T) {
	fake := fakecf.New("k")
	fake.Accounts["b"] = "Second"
	srv := httptest.NewServer(fake)
	defer srv.Close()
	t.Setenv("API_KEY", "k")
	t.Setenv("CLOUDFLARE_API_URL", srv.URL)
	var out bytes.Buffer
	if err := run(context.Background(), []string{"check"}, &out); err == nil || !strings.Contains(err.Error(), "Second") {
		t.Errorf("want an error that lists the accounts, got %v", err)
	}
	t.Setenv("ACCOUNT_ID", fakecf.AccountID+",b")
	if err := run(context.Background(), []string{"check"}, &out); err != nil || !strings.Contains(out.String(), "Account: Second") {
		t.Errorf("%v\n%s", err, out.String())
	}
}

func TestCheckWithABadToken(t *testing.T) {
	srv := httptest.NewServer(fakecf.New("right"))
	defer srv.Close()
	t.Setenv("API_KEY", "wrong")
	t.Setenv("ACCOUNT_ID", fakecf.AccountID)
	t.Setenv("CLOUDFLARE_API_URL", srv.URL)
	if err := run(context.Background(), []string{"check"}, io.Discard); err == nil {
		t.Fatal("want an error")
	}
}

// v1 called Cloudflare during the scrape, so a slow API meant a failed scrape.
func TestScrapeDoesNotWaitForCloudflare(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	c := cloudflare.New("k", "a", slow.URL, "test")
	s := collect.NewScheduler("", collect.Tasks(c, collect.Options{Enabled: func(string) bool { return true }, Interval: time.Minute}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Start(ctx)
	srv := httptest.NewServer(web.Handler(c, []*collect.Scheduler{s}, "test", false))
	defer srv.Close()

	client := http.Client{Timeout: 3 * time.Second}
	for path, want := range map[string]int{"/metrics": 200, "/healthz": 200, "/readyz": 503, "/": 200, "/nope": 404} {
		resp, err := client.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", path, resp.StatusCode, want)
		}
		if path == "/metrics" && !strings.Contains(string(body), "zerotrust_exporter_up 1") {
			t.Errorf("metrics are missing: %s", body)
		}
	}
}

func TestMetricReferenceIsCurrent(t *testing.T) {
	got, err := os.ReadFile(filepath.Join("docs", "METRICS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != metrics.Markdown() {
		t.Error("docs/METRICS.md is out of date: run go run . -list-metrics > docs/METRICS.md")
	}
}

func TestDocsAndExamplesUseRealMetrics(t *testing.T) {
	known := map[string]bool{}
	for _, d := range metrics.All() {
		known[d.Name] = true
	}
	name := regexp.MustCompile(`\bzerotrust_[a-z0-9_]+\b`)
	files, err := filepath.Glob(filepath.Join("examples", "grafana", "dashboards", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no dashboards found: %v", err)
	}
	for _, f := range append(files, "README.md", filepath.Join("examples", "alerts.yml")) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Error(err)
			continue
		}
		for _, m := range name.FindAllString(string(data), -1) {
			if !known[m] {
				t.Errorf("%s uses unknown metric %s", f, m)
			}
		}
	}
}
