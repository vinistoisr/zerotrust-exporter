package collect

import (
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

// Permission names as shown when creating a token in the Cloudflare dashboard.
const (
	PermZeroTrust = "Zero Trust: Read"
	PermTunnel    = "Cloudflare Tunnel: Read"
	PermAnalytics = "Account Analytics: Read"
	PermMagicWAN  = "Magic WAN: Read"
	PermPII       = "Zero Trust: PII: Read"
)

// Options controls what is collected.
type Options struct {
	Enabled func(group string) bool
	// Interval is how often fast-changing data is refreshed.
	Interval time.Duration
	// AnalyticsDelay is how far behind now analytics queries stay, because
	// Cloudflare's analytics take a few minutes to fill in.
	AnalyticsDelay time.Duration
	// PersonalData allows series that name individual users or devices.
	PersonalData bool
	// DeviceHealth adds CPU, memory, disk, battery and Wi-Fi per device.
	DeviceHealth bool

	Now func() time.Time
}

type set struct {
	c   *cloudflare.Client
	opt Options

	fleetMu   sync.Mutex
	fleet     []fleetDevice
	fleetErr  error
	fleetTime time.Time
}

// Tasks returns the enabled tasks.
func Tasks(c *cloudflare.Client, opt Options) []Task {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	s := &set{c: c, opt: opt}
	fast := opt.Interval
	medium := 2 * fast
	slow := 10 * fast

	all := []Task{
		{"api_token", "", "none", slow, s.apiToken},

		{"tunnels_cloudflared", "tunnels", PermTunnel, fast, s.tunnels("cfd_tunnel", "cloudflared")},
		{"tunnels_warp_connector", "tunnels", PermTunnel, fast, s.tunnels("warp_connector", "warp_connector")},
		{"private_network", "tunnels", PermAnalytics, medium, s.privateNetwork()},
		{"tunnel_routes", "tunnels", PermTunnel, slow, s.tunnelRoutes},

		{"devices_summary", "devices", PermZeroTrust, fast, s.devicesSummary},
		{"devices_registered", "devices", PermZeroTrust, 5 * fast, s.devicesRegistered},
		{"devices_global_disconnect", "devices", PermZeroTrust, fast, s.globalDisconnect},

		{"devices_connection", "devices", PermAnalytics, medium, s.devicesConnection},
		{"devices_posture", "devices", PermZeroTrust, medium, s.devicePosture()},
		{"devices_client_events", "devices", PermAnalytics, medium, s.clientEvents()},

		{"users", "users", PermZeroTrust, medium, s.users},

		{"access_applications", "access", PermZeroTrust, slow, s.accessApps},
		{"access_service_tokens", "access", PermZeroTrust, slow, s.serviceTokens},
		{"access_mtls_certificates", "access", PermZeroTrust, slow, s.accessCerts},
		{"access_saml_certificates", "access", PermZeroTrust, slow, s.samlCerts},
		{"access_logins", "access", PermAnalytics, fast, s.accessLogins()},

		{"gateway_policies", "gateway", PermZeroTrust, slow, s.gatewayRules},
		{"gateway_certificates", "gateway", PermZeroTrust, slow, s.gatewayCerts},
		{"gateway_dns", "gateway", PermAnalytics, fast, s.gatewayDNS()},
		{"gateway_http", "gateway", PermAnalytics, fast, s.gatewayHTTP()},
		{"gateway_network", "gateway", PermAnalytics, fast, s.gatewayNetwork()},

		{"gateway_dns_categories", "gateway", PermAnalytics, medium, s.dnsCategories()},
		{"gateway_dns_latency", "gateway", PermAnalytics, medium, s.dnsLatency},
		{"browser_isolation", "gateway", PermAnalytics, medium, s.isolation()},
		{"shadow_it", "gateway", PermAnalytics, slow, s.shadowIT},

		{"dex_fleet", "dex", PermZeroTrust + " and " + PermAnalytics, medium, s.dexQuantiles},
		{"dex_tests", "dex", PermZeroTrust, medium, s.dexTests},

		{"casb_integrations", "casb", PermZeroTrust, slow, s.casbIntegrations},
		{"casb_findings", "casb", PermZeroTrust, slow, s.casbFindings},
		{"user_risk", "risk", PermPII, slow, s.userRisk},

		{"audit_log", "audit", PermAnalytics, medium, s.auditLog()},
		{"logpush", "logpush", PermAnalytics, medium, s.logpush()},

		{"magic_wan_health", "mwan", PermAnalytics, fast, s.magicHealth},
		{"magic_wan_traffic", "mwan", PermAnalytics, fast, s.magicTraffic()},
		{"magic_wan_connectors", "mwan", PermMagicWAN, fast, s.magicConnectors},
	}
	if opt.PersonalData {
		all = append(all, Task{"devices_connected", "devices", PermZeroTrust, fast, s.devicesConnected})
	}

	var out []Task
	for _, t := range all {
		if t.Group == "" || opt.Enabled(t.Group) {
			out = append(out, t)
		}
	}
	return out
}

func (s *set) apiToken(ctx context.Context) (*metrics.Batch, error) {
	var tok struct {
		ExpiresOn time.Time `json:"expires_on"`
	}
	// Tokens can belong to a user or to an account, with an endpoint for each.
	_, err := s.c.Get(ctx, s.c.Account("tokens/verify"), nil, &tok)
	if err != nil {
		if _, uerr := s.c.Get(ctx, "/user/tokens/verify", nil, &tok); uerr != nil {
			return nil, uerr
		}
	}
	b := metrics.NewBatch()
	setTime(b, metrics.TokenExpiry, tok.ExpiresOn)
	return b, nil
}

// setTime records a timestamp and skips missing ones.
func setTime(b *metrics.Batch, d *metrics.Def, t time.Time, labels ...string) {
	if t.Unix() > 0 {
		b.Set(d, float64(t.Unix()), labels...)
	}
}

func query(kv ...string) url.Values {
	q := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	return q
}
