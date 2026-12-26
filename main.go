// Zero Trust Exporter exposes Cloudflare Zero Trust data as Prometheus metrics.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/collect"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/config"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/fakecf"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/web"
)

// version is set at build time.
var version = "dev"

func main() {
	if version == "dev" {
		if bi, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(bi.Main.Version, "v") {
			version = bi.Main.Version
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	command := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command, args = args[0], args[1:]
	}
	if command == "healthcheck" {
		return healthcheck(ctx)
	}
	if command != "" && command != "check" {
		return fmt.Errorf("unknown command %q (try -help)", command)
	}

	cfg, err := config.Load(args, os.Getenv, os.Stderr)
	if err != nil {
		return err
	}
	switch {
	case cfg.Version:
		fmt.Fprintln(out, version)
		return nil
	case cfg.ListMetrics:
		fmt.Fprint(out, metrics.Markdown())
		return nil
	}
	level := slog.LevelInfo
	if cfg.Debug {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	if cfg.Demo {
		demo := httptest.NewServer(fakecf.New(fakecf.Token))
		defer demo.Close()
		cfg.APIURL, cfg.APIKey, cfg.AccountIDs = demo.URL, fakecf.Token, []string{fakecf.AccountID}
	}
	client := cloudflare.New(cfg.APIKey, "", cfg.APIURL, "zerotrust-exporter/"+version)
	accounts, err := findAccounts(ctx, client, cfg.AccountIDs)
	if err != nil {
		return err
	}
	// Every account shares the token's rate limit, so many accounts are read
	// less often.
	interval := cfg.Interval * time.Duration((len(accounts)+3)/4)
	var scheds []*collect.Scheduler
	for _, a := range accounts {
		scheds = append(scheds, collect.NewScheduler(a.Name, collect.Tasks(client.ForAccount(a.ID), collect.Options{
			Enabled:        cfg.Enabled,
			Interval:       interval,
			AnalyticsDelay: cfg.AnalyticsDelay,
			PersonalData:   cfg.PersonalData,
			DeviceHealth:   cfg.DeviceHealth,
		})))
	}
	if command == "check" {
		return check(ctx, scheds, out)
	}
	return serve(ctx, cfg, client, scheds)
}

func serve(ctx context.Context, cfg *config.Config, client *cloudflare.Client, scheds []*collect.Scheduler) error {
	ln, err := net.Listen("tcp", cfg.Addr())
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: web.Handler(client, scheds, version, cfg.Demo), ReadHeaderTimeout: 10 * time.Second}
	for _, s := range scheds {
		s.Start(ctx)
	}
	if ip := ln.Addr().(*net.TCPAddr).IP; cfg.PersonalData && !cfg.Demo && !ip.IsLoopback() {
		slog.Warn("metrics include user emails and device names, and anyone who can reach this address can read them; set PERSONAL_DATA=false to leave them out")
	}
	if cfg.DeviceHealth && !cfg.PersonalData {
		slog.Warn("DEVICE_HEALTH has no effect without PERSONAL_DATA=true, because its series name each device")
	}
	slog.Info("listening", "address", ln.Addr().String(), "version", version, "demo", cfg.Demo)

	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

type account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// findAccounts returns the configured accounts with their names, or the only
// account the token can list if none are configured.
func findAccounts(ctx context.Context, c *cloudflare.Client, ids []string) ([]account, error) {
	if len(ids) == 1 {
		return []account{{ID: ids[0]}}, nil // the name is only needed to tell several apart
	}
	list, err := cloudflare.ListPages[account](ctx, c, "/accounts", nil, 50)
	if len(ids) > 1 {
		// Names are a nicety: a token without permission to list accounts still works.
		names, used := map[string]string{}, map[string]bool{}
		for _, a := range list {
			names[a.ID] = a.Name
		}
		var out []account
		for _, id := range ids {
			name := names[id]
			if name == "" || used[name] {
				name = id
			}
			used[name] = true
			out = append(out, account{ID: id, Name: name})
		}
		return out, nil
	}
	switch {
	case err != nil:
		return nil, fmt.Errorf("could not look up the account, set ACCOUNT_ID instead: %w", err)
	case len(list) == 0:
		return nil, errors.New("this token cannot list accounts, so set ACCOUNT_ID. " +
			"It is the 32-character code after dash.cloudflare.com/ in your browser's address bar. " +
			"Or add the Account Settings: Read permission to the token")
	case len(list) > 1:
		var sb strings.Builder
		for _, a := range list {
			fmt.Fprintf(&sb, "\n  %s  %s", a.ID, a.Name)
		}
		return nil, fmt.Errorf("the token can see %d accounts, set ACCOUNT_ID to one, or to several separated by commas:%s", len(list), sb.String())
	}
	return list, nil
}

// check runs every collector once and reports what the token can read.
func check(ctx context.Context, scheds []*collect.Scheduler, out io.Writer) error {
	slog.SetDefault(slog.New(slog.DiscardHandler)) // the table says it all
	failed := 0
	for _, sched := range scheds {
		if len(scheds) > 1 {
			fmt.Fprintf(out, "\nAccount: %s\n", sched.Account)
		}
		states := sched.RunOnce(ctx)
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "COLLECTOR\tRESULT\tSERIES\tDETAIL")
		denied := 0
		for _, s := range states {
			result, detail := "ok", ""
			switch {
			case !s.Ran:
				result, detail = "not run", "interrupted"
				failed++
			case s.Unavailable:
				result, detail = "not available", "this account's plan does not include it"
			case s.Denied:
				result, detail = "no permission", "needs "+s.Permission
				denied++
			case s.Err != nil:
				result, detail = "failed", strings.ReplaceAll(s.Err.Error(), "\n", "; ")
				failed++
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", s.Name, result, s.Series, detail)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		if denied == len(states) {
			return errors.New("the token cannot read anything: check that it is valid and belongs to this account")
		}
		if denied > 0 {
			fmt.Fprintf(out, "\nNot permitted: %d. Add the permission to the token, or ignore it. The rest work without it.\n", denied)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d collectors failed", failed)
	}
	return nil
}

// healthcheck lets the container check itself, as its image has no shell or curl.
func healthcheck(ctx context.Context) error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "9184"
	}
	host := os.Getenv("INTERFACE")
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: %s", resp.Status)
	}
	return nil
}
