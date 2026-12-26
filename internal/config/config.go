// Package config reads settings from the environment and command-line flags.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Group is a set of collectors that can be switched on or off together.
type Group struct {
	Name    string
	Default bool
	Help    string
}

// Groups lists every collector group. The name is the flag, and in upper case
// the environment variable.
var Groups = []Group{
	{"tunnels", true, "Cloudflare Tunnel and WARP Connector status"},
	{"devices", true, "connected and registered devices, posture checks and connection quality"},
	{"users", true, "users and seats"},
	{"access", true, "Access applications, logins, service tokens and certificates"},
	{"gateway", true, "Gateway policies, certificates, DNS, HTTP and network activity, browser isolation and shadow IT"},
	{"dex", true, "Digital Experience Monitoring tests"},
	{"casb", true, "CASB integrations and findings"},
	{"risk", true, "user risk levels"},
	{"audit", true, "account audit log activity"},
	{"logpush", true, "Logpush delivery"},
	{"mwan", false, "Magic WAN tunnels and connectors"},
}

// Config holds every setting.
type Config struct {
	APIKey     string
	AccountIDs []string // empty means find it
	APIURL     string

	Interface string
	Port      int
	Debug     bool

	Interval       time.Duration
	AnalyticsDelay time.Duration
	PersonalData   bool
	DeviceHealth   bool

	Demo        bool
	ListMetrics bool
	Version     bool

	groups map[string]*bool
}

// Enabled reports whether a collector group is on.
func (c *Config) Enabled(group string) bool {
	v := c.groups[group]
	return v != nil && *v
}

// Addr is the address to listen on.
func (c *Config) Addr() string { return net.JoinHostPort(c.Interface, strconv.Itoa(c.Port)) }

// Load reads the environment, then flags, which take priority.
func Load(args []string, getenv func(string) string, output io.Writer) (*Config, error) {
	c := &Config{groups: map[string]*bool{}}
	var errs []error

	// An empty variable counts as unset, as Compose files often produce them.
	env := func(names ...string) string {
		for _, n := range names {
			if v := strings.TrimSpace(getenv(n)); v != "" {
				return v
			}
		}
		return ""
	}
	envBool := func(name string, def bool) bool {
		v := env(name)
		if v == "" {
			return def
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false, got %q", name, v))
			return def
		}
		return b
	}
	envDuration := func(name string, def time.Duration) time.Duration {
		v := env(name)
		if v == "" {
			return def
		}
		d, err := time.ParseDuration(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be a duration such as 60s or 5m, got %q", name, v))
			return def
		}
		return d
	}

	apiKey := env("API_KEY", "CLOUDFLARE_API_TOKEN")
	if path := env("API_KEY_FILE"); path != "" && apiKey == "" {
		data, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("API_KEY_FILE: %w", err))
		}
		apiKey = strings.TrimSpace(string(data))
	}
	port := 9184
	if v := env("PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("PORT must be a number, got %q", v))
		}
		port = p
	}

	fs := flag.NewFlagSet("zerotrust-exporter", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.Usage = func() {
		fmt.Fprint(output, "Usage:\n"+
			"  zerotrust-exporter [flags]        run the exporter\n"+
			"  zerotrust-exporter check [flags]  test the token and show what it can read\n\n"+
			"Every setting can also be an environment variable. See the README.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	// The default is not passed to the flag package, which would print the
	// token in the help text.
	flagKey := fs.String("apikey", "", "Cloudflare API token. Prefer the API_KEY variable, which other users cannot see in the process list")
	accounts := fs.String("accountid", env("ACCOUNT_ID", "CLOUDFLARE_ACCOUNT_ID"), "Cloudflare account ID, or several separated by commas (found automatically if the token can list exactly one)")
	fs.StringVar(&c.Interface, "interface", env("INTERFACE"), "address to listen on (default all)")
	fs.IntVar(&c.Port, "port", port, "port to listen on")
	fs.BoolVar(&c.Debug, "debug", envBool("DEBUG", false), "log more detail")
	fs.DurationVar(&c.Interval, "interval", envDuration("INTERVAL", time.Minute), "how often to refresh fast-changing data")
	fs.DurationVar(&c.AnalyticsDelay, "analytics-delay", envDuration("ANALYTICS_DELAY", 5*time.Minute), "how far behind now to read analytics, which take time to fill in")
	fs.BoolVar(&c.PersonalData, "personal-data", envBool("PERSONAL_DATA", false), "include series that name individual users and devices (on by default if -devices or -users is turned on explicitly, as in v1, and in the demo)")
	fs.BoolVar(&c.DeviceHealth, "device-health", envBool("DEVICE_HEALTH", false), "include CPU, memory, disk, battery and Wi-Fi for each device")
	fs.BoolVar(&c.Demo, "demo", envBool("DEMO", false), "serve made-up data, with no Cloudflare account needed")
	fs.BoolVar(&c.ListMetrics, "list-metrics", false, "print the metric reference as Markdown and exit")
	fs.BoolVar(&c.Version, "version", false, "print the version and exit")
	for _, g := range Groups {
		c.groups[g.Name] = fs.Bool(g.Name, envBool(strings.ToUpper(g.Name), g.Default), "collect "+g.Help)
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		errs = append(errs, fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}

	c.APIKey = apiKey
	if *flagKey != "" {
		c.APIKey = *flagKey
	}
	c.APIURL = env("CLOUDFLARE_API_URL")
	for _, id := range strings.Split(*accounts, ",") {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(c.AccountIDs, id) {
			c.AccountIDs = append(c.AccountIDs, id)
		}
	}

	if c.Port < 1 || c.Port > 65535 {
		errs = append(errs, fmt.Errorf("port must be between 1 and 65535, got %d", c.Port))
	}
	if c.Interval < 15*time.Second {
		errs = append(errs, fmt.Errorf("interval must be at least 15s, got %s", c.Interval))
	}
	if c.AnalyticsDelay < 0 || c.AnalyticsDelay > time.Hour {
		errs = append(errs, fmt.Errorf("analytics delay must be between 0 and 1h, got %s", c.AnalyticsDelay))
	}
	if c.Demo && !isSet(fs, env, "mwan") {
		*c.groups["mwan"] = true // show everything in the demo
	}
	if !isSet(fs, env, "personal-data") {
		// In v1, turning on devices or users is what exported names and emails,
		// so asking for either still does. Their v2 defaults do not count.
		asked := func(group string) bool { return c.Enabled(group) && isSet(fs, env, group) }
		c.PersonalData = c.Demo || asked("devices") || asked("users")
	}
	if c.APIKey == "" && !c.Demo && !c.ListMetrics && !c.Version {
		errs = append(errs, errors.New("no Cloudflare API token: set API_KEY, or try -demo to look around without one"))
	}
	return c, errors.Join(errs...)
}

// isSet reports whether a setting was given as a variable or a flag, rather
// than left at its default.
func isSet(fs *flag.FlagSet, env func(...string) string, name string) bool {
	set := env(strings.ToUpper(strings.ReplaceAll(name, "-", "_"))) != ""
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}
