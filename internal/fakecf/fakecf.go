// Package fakecf is a stand-in for the Cloudflare API with made-up data. It backs
// demo mode and the tests. It rejects requests that Cloudflare's published schema
// does not allow, but it is not proof that the real API accepts them.
package fakecf

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Token and AccountID are the only credentials the fake accepts.
const (
	Token     = "demo-token"
	AccountID = "00000000000000000000000000000000"
)

type obj = map[string]any

// Server is the fake API.
type Server struct {
	token string
	Now   func() time.Time
	// Accounts maps IDs to names.
	Accounts map[string]string

	mu sync.Mutex
	// overrides replaces the response for a path, relative to the account.
	overrides map[string]http.HandlerFunc
	requests  []Request
}

// Request is a recorded call.
type Request struct {
	Method, Path string
	Query        url.Values
	Body         string
}

func New(token string) *Server {
	return &Server{token: token, Accounts: map[string]string{AccountID: "Demo"}, Now: time.Now, overrides: map[string]http.HandlerFunc{}}
}

// Override replaces one endpoint. A nil handler restores it.
func (s *Server) Override(path string, h http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h == nil {
		delete(s.overrides, path)
		return
	}
	s.overrides[path] = h
}

// Requests returns the calls made so far.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	for id := range s.Accounts {
		path = strings.TrimPrefix(path, "/accounts/"+id+"/")
	}
	body := ""
	if r.Method == http.MethodPost {
		body = readAll(r)
	}
	s.mu.Lock()
	override := s.overrides[path]
	if len(s.requests) < 10000 { // enough for tests, bounded for demo mode
		s.requests = append(s.requests, Request{r.Method, path, r.URL.Query(), body})
	}
	s.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+s.token {
		Fail(w, http.StatusForbidden, 10000, "Authentication error")
		return
	}
	if override != nil {
		override(w, r)
		return
	}
	if r.URL.Path == "/graphql" {
		s.graphql(w, body)
		return
	}
	s.rest(w, r, path)
}

func readAll(r *http.Request) string {
	var raw json.RawMessage
	if json.NewDecoder(r.Body).Decode(&raw) != nil {
		return ""
	}
	return string(raw)
}

// OK writes a successful response.
func OK(w http.ResponseWriter, result any, info any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(obj{"success": true, "errors": []any{}, "messages": []any{}, "result": result, "result_info": info})
}

// Fail writes an error response.
func Fail(w http.ResponseWriter, status, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(obj{"success": false, "errors": []obj{{"code": code, "message": msg}}, "messages": []any{}, "result": nil})
}

// limits is the largest per_page the schema allows, where it sets one.
var limits = map[string]int{
	"cfd_tunnel": 1000, "warp_connector": 1000, "dex/fleet-status/devices": 50,
	"dex/tests/overview": 50, "access/users": 1000, "zt_risk_scoring/summary": 100,
}

func (s *Server) rest(w http.ResponseWriter, r *http.Request, path string) {
	q := r.URL.Query()
	if lim, ok := limits[path]; ok {
		if n, _ := strconv.Atoi(q.Get("per_page")); n > lim {
			Fail(w, http.StatusBadRequest, 1001, "per_page too large")
			return
		}
	}
	require := func(names ...string) bool {
		for _, n := range names {
			if q.Get(n) == "" {
				Fail(w, http.StatusBadRequest, 1002, "missing parameter "+n)
				return false
			}
		}
		return true
	}
	now := s.Now().UTC()

	switch {
	case path == "/accounts":
		var list []obj
		for id, name := range s.Accounts {
			list = append(list, obj{"id": id, "name": name})
		}
		page(w, q, list)
	case path == "tokens/verify":
		OK(w, obj{"status": "active", "expires_on": stamp(now.AddDate(0, 0, 90))}, nil)
	case path == "cfd_tunnel":
		page(w, q, s.tunnels(now))
	case path == "warp_connector":
		page(w, q, []obj{{"id": id(20), "name": "warehouse-lan", "status": "healthy", "connections": conns(1, 1, "2026.11.0")}})
	case path == "teamnet/routes":
		page(w, q, []obj{
			{"network": "10.0.0.0/16", "tunnel_id": id(1), "tunnel_name": "office"},
			{"network": "10.1.0.0/16", "tunnel_id": id(1), "tunnel_name": "office"},
			{"network": "172.16.0.0/20", "tunnel_id": id(2), "tunnel_name": "datacenter"},
		})
	case path == "dex/fleet-status/devices":
		if require("from", "to", "page", "per_page") {
			page(w, q, s.fleet(now))
		}
	case path == "dex/fleet-status/live":
		if require("since_minutes") {
			OK(w, obj{"deviceStats": s.live(now)}, nil)
		}
	case path == "devices/physical-devices":
		s.physical(w, q, now)
	case path == "devices/resilience/disconnect":
		OK(w, obj{"disconnect": false, "timestamp": stamp(now)}, nil)
	case path == "access/users":
		page(w, q, people())
	case path == "access/apps":
		page(w, q, []obj{
			{"id": id(301), "name": "Wiki", "type": "self_hosted", "policies": []obj{{"decision": "allow", "include": []obj{{"email_domain": obj{"domain": "example.com"}}}}}},
			{"id": id(302), "name": "Payroll", "type": "saas"},
			{"id": id(303), "name": "Grafana", "type": "self_hosted"},
			{"id": id(305), "name": "Public status page", "type": "self_hosted", "policies": []obj{{"decision": "bypass", "include": []obj{{"everyone": obj{}}}}}},
			{"id": id(304), "name": "Bastion", "type": "ssh"},
		})
	case path == "access/service_tokens":
		page(w, q, []obj{
			{"id": id(401), "name": "ci-deploy", "expires_at": stamp(now.AddDate(0, 0, 12)), "last_seen_at": stamp(now.Add(-time.Hour))},
			{"id": id(402), "name": "backup-job", "expires_at": stamp(now.AddDate(0, 6, 0)), "last_seen_at": nil},
		})
	case path == "access/certificates":
		page(w, q, []obj{{"id": id(411), "name": "iot-ca", "expires_on": stamp(now.AddDate(0, 2, 0))}})
	case path == "access/saml_certificates":
		page(w, q, []obj{{"uid": id(421), "current_certificate": obj{"not_after": stamp(now.AddDate(1, 0, 0))}}})
	case path == "gateway/rules":
		OK(w, []obj{
			{"id": id(501), "name": "Block malware", "action": "block", "enabled": true},
			{"id": id(502), "name": "Block social media", "action": "block", "enabled": true},
			{"id": id(503), "name": "Isolate webmail", "action": "isolate", "enabled": true, "warning_status": "This policy never matches"},
			{"id": id(504), "name": "Old allow list", "action": "allow", "enabled": false},
		}, nil)
	case path == "gateway/certificates":
		OK(w, []obj{{"id": id(511), "type": "gateway_managed", "in_use": true, "expires_on": stamp(now.AddDate(3, 0, 0))}}, nil)
	case path == "gateway/categories":
		OK(w, []obj{
			{"id": 1, "name": "Ads", "subcategories": nil},
			{"id": 21, "name": "Security threats", "subcategories": []obj{{"id": 117, "name": "Malware"}, {"id": 131, "name": "Phishing"}}},
			{"id": 24, "name": "Society & Lifestyle", "subcategories": []obj{{"id": 149, "name": "Social Networks"}}},
			{"id": 26, "name": "Technology", "subcategories": nil},
		}, nil)
	case path == "devices/logs/posture":
		if require("since", "until") {
			s.posture(w, q, now)
		}
	case path == "dex/tests/overview":
		s.dexOverview(w, q, now)
	case strings.HasPrefix(path, "dex/traceroute-tests/"):
		if require("timeStart", "timeEnd", "interval") {
			OK(w, obj{"kind": "traceroute", "tracerouteStats": obj{
				"roundTripTimeMs": slots(now, 24, 6), "hopsCount": slots(now, 9, 1),
				"packetLossPct": slots(now, 0.4, 0.4), "availabilityPct": slots(now, 99.5, 0.5)}}, nil)
		}
	case strings.HasPrefix(path, "dex/http-tests/"):
		if require("timeStart", "timeEnd", "interval") {
			OK(w, obj{"kind": "http", "httpStats": obj{
				"availabilityPct": slots(now, 99, 1), "resourceFetchTimeMs": slots(now, 310, 60),
				"serverResponseTimeMs": slots(now, 140, 30), "dnsResponseTimeMs": slots(now, 18, 5)}}, nil)
		}
	case path == "one/integrations":
		OK(w, []obj{
			{"name": "Google", "status": "Healthy", "application": obj{"display_name": "Google Workspace"}},
			{"name": "GitHub", "status": "Unhealthy", "application": obj{"display_name": "GitHub"}},
		}, obj{"page": 1, "per_page": 50, "count": 2, "total_count": 2})
	case path == "data-security/posture/findings":
		page(w, q, []obj{
			{"active_count": 3, "finding": obj{"severity": "High", "vendor": "GOOGLE_WORKSPACE"}},
			{"active_count": 11, "finding": obj{"severity": "Medium", "vendor": "GOOGLE_WORKSPACE"}},
			{"active_count": 2, "finding": obj{"severity": "Medium", "vendor": "GITHUB"}, "severity_override": obj{"severity": "Low"}},
		})
	case path == "zt_risk_scoring/summary":
		OK(w, obj{"users": []obj{{"max_risk_level": "low"}, {"max_risk_level": "low"}, {"max_risk_level": "high"}}},
			obj{"page": 1, "per_page": 100, "count": 3, "total_count": 3})
	case path == "magic/connectors":
		OK(w, []obj{{"id": id(601), "last_heartbeat": stamp(now.Add(-20 * time.Second)), "last_seen_version": "2026.10.1", "device": obj{"serial_number": "DEMO-0001"}}}, nil)
	default:
		Fail(w, http.StatusNotFound, 7003, "no such endpoint: "+path)
	}
}

// page returns one page of a list, as Cloudflare does.
func page(w http.ResponseWriter, q url.Values, all []obj) {
	p, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("per_page"))
	p, size = max(p, 1), max(size, 1)
	from := min((p-1)*size, len(all))
	to := min(from+size, len(all))
	OK(w, all[from:to], obj{"page": p, "per_page": size, "count": to - from, "total_count": len(all)})
}

func id(n int) string          { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
func stamp(t time.Time) string { return t.Format(time.RFC3339) }
func wave(t time.Time, m int) float64 {
	return math.Sin(float64(t.Unix()) / 60 / float64(m) * 2 * math.Pi)
}

func conns(connectors, each int, version string) []obj {
	var out []obj
	for c := range connectors {
		for range each {
			out = append(out, obj{"client_id": id(900 + c), "client_version": version, "colo_name": "yvr01"})
		}
	}
	return out
}

func (s *Server) tunnels(now time.Time) []obj {
	// "branch" drops out now and then, so status changes are visible.
	branch := obj{"id": id(3), "name": "branch", "status": "healthy", "connections": conns(1, 4, "2026.9.1")}
	if now.Minute()%20 >= 15 {
		branch["status"], branch["connections"] = "down", []obj{}
		branch["conns_inactive_at"] = stamp(now.Truncate(20 * time.Minute).Add(15 * time.Minute))
	}
	return []obj{
		{"id": id(1), "name": "office", "status": "healthy", "connections": conns(2, 4, "2026.11.1")},
		{"id": id(2), "name": "datacenter", "status": "degraded", "connections": conns(1, 2, "2026.11.1")},
		branch,
		{"id": id(4), "name": "new-site", "status": "inactive", "connections": []obj{}},
	}
}

func people() []obj {
	out := make([]obj, 30)
	for i := range out {
		out[i] = obj{"id": id(1000 + i), "email": fmt.Sprintf("user%02d@example.com", i), "access_seat": i%5 != 0, "gateway_seat": i%3 != 0}
	}
	return out
}

var platforms = []string{"windows", "mac", "linux", "ios", "android"}

func (s *Server) fleet(now time.Time) []obj {
	n := 20 + int(6*wave(now, 45))
	out := make([]obj, n)
	for i := range out {
		out[i] = obj{
			"deviceId": id(2000 + i), "deviceName": fmt.Sprintf("laptop-%02d", i), "personEmail": fmt.Sprintf("user%02d@example.com", i),
			"colo": []string{"YVR", "SEA", "YYZ", "LHR", "YVR", "SIN", "FRA", "YYZ"}[i%8], "mode": "warp", "platform": platforms[i%5], "status": "connected",
			"version": []string{"2026.10.118", "2026.9.558"}[i%2],
			"cpuPct":  20 + 15*wave(now.Add(time.Duration(i)*time.Minute), 15), "ramUsedPct": 55.0, "diskUsagePct": 61.0, "batteryPct": 80.0, "wifiStrengthDbm": -58,
		}
	}
	return out
}

func (s *Server) live(now time.Time) obj {
	count := func(key string) []obj {
		n := map[string]int{}
		for _, d := range s.fleet(now) {
			n[d[key].(string)]++
		}
		var out []obj
		for v, c := range n {
			out = append(out, obj{"value": v, "uniqueDevicesTotal": c})
		}
		return out
	}
	return obj{"byStatus": append(count("status"), obj{"value": "disconnected", "uniqueDevicesTotal": 3}),
		"byMode": count("mode"), "byPlatform": count("platform"), "byVersion": count("version"), "byColo": count("colo")}
}

func (s *Server) physical(w http.ResponseWriter, q url.Values, now time.Time) {
	all := make([]obj, 130)
	for i := range all {
		all[i] = obj{"id": id(2000 + i), "name": fmt.Sprintf("laptop-%02d", i), "device_type": platforms[i%5], "last_seen_at": stamp(now.Add(-time.Duration(i) * 6 * time.Hour))}
	}
	from, _ := strconv.Atoi(q.Get("cursor"))
	size, _ := strconv.Atoi(q.Get("per_page"))
	to, cursor := min(from+max(size, 1), len(all)), ""
	if to < len(all) {
		cursor = strconv.Itoa(to)
	}
	OK(w, all[min(from, to):to], obj{"cursor": cursor, "count": to - from, "per_page": size, "total_count": len(all)})
}

// posture returns one result per device and rule in the requested period.
func (s *Server) posture(w http.ResponseWriter, q url.Values, now time.Time) {
	var all []obj
	for i := range s.fleet(now) {
		for r, rule := range []string{"Disk encrypted", "OS up to date", "Firewall on"} {
			all = append(all, obj{"timestamp": stamp(now.Add(-time.Minute)), "device": obj{"id": id(2000 + i)},
				"posture": obj{"id": id(800 + r), "name": rule, "type": []string{"disk_encryption", "os_version", "firewall"}[r], "success": (i+r*5)%9 != 0}})
		}
	}
	p, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("per_page"))
	from := min((max(p, 1)-1)*size, len(all))
	to := min(from+size, len(all))
	// Like Cloudflare, this reports the count of this page as the total.
	OK(w, all[from:to], obj{"page": p - 1, "per_page": size, "count": to - from, "total_count": to - from})
}

func slots(now time.Time, base, swing float64) obj {
	var out []obj
	for m := 59; m >= 0; m-- {
		t := now.Add(-time.Duration(m) * time.Minute).Truncate(time.Minute)
		var v any = math.Round((base+swing*wave(t, 30))*10) / 10
		if m == 0 {
			v = nil // the current minute has no data yet
		}
		out = append(out, obj{"timestamp": stamp(t), "value": v})
	}
	return obj{"slots": out}
}

func (s *Server) dexOverview(w http.ResponseWriter, q url.Values, now time.Time) {
	hist := func(ms float64) obj {
		return obj{"history": []obj{
			{"avgMs": math.Round(ms + ms/8*wave(now, 30)), "timePeriod": obj{"value": 1, "units": "hours"}},
			{"avgMs": ms, "timePeriod": obj{"value": 24, "units": "hours"}}}}
	}
	tests := []obj{
		{"id": id(701), "name": "Wiki", "kind": "http", "enabled": true, "description": "Internal wiki", "host": "https://wiki.example.com", "httpResults": obj{"resourceFetchTime": hist(310)}},
		{"id": id(702), "name": "DNS path", "kind": "traceroute", "enabled": true, "description": "Path to 1.1.1.1", "host": "1.1.1.1", "tracerouteResults": obj{"roundTripTime": hist(24)}},
		{"id": id(703), "name": "Retired", "kind": "http", "enabled": false, "description": "", "host": "https://old.example.com", "httpResults": nil},
	}
	if p, _ := strconv.Atoi(q.Get("page")); p > 1 {
		tests = nil
	}
	OK(w, obj{"tests": tests}, nil)
}

func (s *Server) graphql(w http.ResponseWriter, body string) {
	var req struct {
		Query     string `json:"query"`
		Variables struct {
			AccountTag string    `json:"accountTag"`
			From       time.Time `json:"from"`
			To         time.Time `json:"to"`
		} `json:"variables"`
	}
	w.Header().Set("Content-Type", "application/json")
	fail := func(msg string) { _ = json.NewEncoder(w).Encode(obj{"data": nil, "errors": []obj{{"message": msg}}}) }
	if err := json.Unmarshal([]byte(body), &req); err != nil || s.Accounts[req.Variables.AccountTag] == "" {
		fail("bad request")
		return
	}
	minutes := req.Variables.To.Sub(req.Variables.From).Minutes()
	if minutes <= 0 {
		fail("empty time range")
		return
	}
	n := func(perMinute float64) float64 {
		return math.Round(perMinute * minutes * (1 + 0.4*wave(req.Variables.To, 40)))
	}
	g := func(count float64, dims obj) obj { return obj{"count": count, "dimensions": dims} }

	var rows []obj
	switch {
	case strings.Contains(req.Query, "gatewayResolverQueriesAdaptiveGroups"):
		for _, l := range []struct {
			name  string
			share float64
		}{{"Head office", 0.6}, {"Branch", 0.3}, {"Warehouse", 0.1}} {
			rows = append(rows,
				g(n(900*l.share), obj{"resolverDecision": 5, "policyName": "", "locationName": l.name}),
				g(n(120*l.share), obj{"resolverDecision": 10, "policyName": "Allow partners", "locationName": l.name}),
				g(n(40*l.share), obj{"resolverDecision": 9, "policyName": "Block malware", "locationName": l.name}),
				g(n(20*l.share), obj{"resolverDecision": 9, "policyName": "Block social media", "locationName": l.name}))
		}
	case strings.Contains(req.Query, "gatewayResolverByCategoryAdaptiveGroups"):
		rows = []obj{
			g(n(400), obj{"categoryId": 26, "resolverDecision": 5}), g(n(150), obj{"categoryId": 1, "resolverDecision": 5}),
			g(n(20), obj{"categoryId": 149, "resolverDecision": 9}), g(n(28), obj{"categoryId": 117, "resolverDecision": 9}),
			g(n(12), obj{"categoryId": 131, "resolverDecision": 9}),
		}
	case strings.Contains(req.Query, "gatewayResolverByRuleExecutionPerformanceAdaptiveGroups"):
		w := wave(req.Variables.To, 25)
		rows = []obj{{"count": 5000, "quantiles": obj{"executionTimeMsP50": 1.2 + 0.2*w, "executionTimeMsP95": 4.1 + w, "executionTimeMsP99": 9 + 3*w}}}
	case strings.Contains(req.Query, "gatewayResolverByCustomResolverGroups"):
		rows = []obj{{"count": 200, "avg": obj{"customResolverTimeInMs": 14 + 4*wave(req.Variables.To, 35)}, "dimensions": obj{"customResolverAddress": "10.0.0.53"}}}
	case strings.Contains(req.Query, "browserIsolationSessionsAdaptiveGroups"):
		rows = []obj{{"count": n(3)}}
	case strings.Contains(req.Query, "browserIsolationUserActionsAdaptiveGroups"):
		rows = []obj{g(n(5), obj{"type": "copy", "decision": "allow"}), g(n(2), obj{"type": "paste", "decision": "block"}), g(n(1), obj{"type": "download", "decision": "block"})}
	case strings.Contains(req.Query, "shadowIt1hGroups"):
		for _, a := range []struct {
			status      string
			apps, users float64
		}{{"approved", 14, 28}, {"in review", 5, 9}, {"unapproved", 3, 4}, {"unreviewed", 22, 19}} {
			rows = append(rows, obj{"sum": obj{"httpHostBytesSent": a.users * 4e7, "httpHostBytesRcvd": a.users * 3e8}, "uniq": obj{"applications": a.apps, "users": a.users}, "dimensions": obj{"applicationStatus": a.status}})
		}
	case strings.Contains(req.Query, "cloudflareTunnelsAnalyticsAdaptiveGroups"):
		rows = []obj{
			{"sum": obj{"bits": n(2.4e9)}, "dimensions": obj{"onRamp": "Warp", "protocol": "TCP"}},
			{"sum": obj{"bits": n(6e8)}, "dimensions": obj{"onRamp": "Warp", "protocol": "UDP"}},
		}
	case strings.Contains(req.Query, "warpClientLogEventsGroups"):
		rows = []obj{g(1, obj{"event": "uninstall_authorization", "level": "warning"}), g(n(2), obj{"event": "client_start", "level": "info"})}
	case strings.Contains(req.Query, "auditLogsGroups"):
		// Now and then, so the dashboard's change markers are easy to see.
		if req.Variables.To.Minute()%10 < 2 {
			rows = []obj{g(2, obj{"resourceProduct": "gateway", "actionType": "update", "actionResult": "success"}), g(1, obj{"resourceProduct": "access", "actionType": "create", "actionResult": "success"})}
		} else {
			rows = []obj{g(n(4), obj{"resourceProduct": "workers", "actionType": "view", "actionResult": "success"})}
		}
	case strings.Contains(req.Query, "logpushHealthAdaptiveGroups"):
		rows = []obj{
			{"count": n(6), "sum": obj{"bytes": n(9e6)}, "dimensions": obj{"jobId": 1001, "destinationType": "r2", "final": 1, "success": 1}},
			{"count": 1, "sum": obj{"bytes": 1e6}, "dimensions": obj{"jobId": 1001, "destinationType": "r2", "final": 0, "success": 0}},
		}
	case strings.Contains(req.Query, "warpDeviceAdaptiveGroups"):
		for i, d := range s.fleet(req.Variables.To) {
			for age := range 3 { // several reports each, newest last in the list
				t := req.Variables.To.Add(-time.Duration(3-age) * 2 * time.Minute)
				rows = append(rows, obj{"dimensions": obj{
					"datetime": stamp(t), "deviceId": d["deviceId"], "status": "connected",
					"handshakeLatencyMs": 18 + 3*float64(i) + 6*wave(t.Add(time.Duration(i)*time.Minute), 20), "estimatedLossPct": float64(i%7) * 0.3,
					"connectionType": []string{"wifi", "wifi", "ethernet", "cellular"}[i%4], "tunnelType": []string{"masque", "masque", "wireguard"}[i%3],
					"ispIPv4Aso": []string{"Example Telecom", "Sample Broadband", "Demo Mobile"}[i%3], "ispIPv4Country": []string{"CA", "US", "GB"}[i%3],
					"firewallEnabled": strconv.FormatBool(i%6 != 0), "alwaysOn": "true", "switchLocked": strconv.FormatBool(i%4 != 0)}})
			}
		}
	case strings.Contains(req.Query, "dexHttpTestResultsAdaptiveGroups"):
		w := 40 * wave(req.Variables.To, 30)
		rows = []obj{{"uniq": obj{"deviceIds": 18}, "quantiles": obj{"resourceFetchTimeMsP50": 290 + w, "resourceFetchTimeMsP95": 620 + 2*w, "resourceFetchTimeMsP99": 900 + 3*w}, "dimensions": obj{"testId": id(701)}}}
	case strings.Contains(req.Query, "dexTracerouteTestResultsAdaptiveGroups"):
		w := 5 * wave(req.Variables.To, 30)
		rows = []obj{{"uniq": obj{"deviceIds": 17}, "quantiles": obj{"roundTripTimeMsP50": 22 + w, "roundTripTimeMsP95": 48 + w, "roundTripTimeMsP99": 95 + 2*w}, "dimensions": obj{"testId": id(702)}}}
	case strings.Contains(req.Query, "gatewayL7RequestsAdaptiveGroups"):
		rows = []obj{g(n(600), obj{"action": "allow"}), g(n(12), obj{"action": "block"}), g(n(8), obj{"action": "isolate"})}
	case strings.Contains(req.Query, "gatewayL4SessionsAdaptiveGroups"):
		rows = []obj{g(n(300), obj{"action": "allow", "transport": "TCP"}), g(n(90), obj{"action": "allow", "transport": "UDP"}), g(n(5), obj{"action": "block", "transport": "TCP"})}
	case strings.Contains(req.Query, "accessLoginRequestsAdaptiveGroups"):
		login := func(rate float64, ok int, idp string, app int, country string) obj {
			return g(n(rate), obj{"isSuccessfulLogin": ok, "identityProvider": idp, "appId": id(app), "country": country})
		}
		rows = []obj{
			login(6, 1, "azureAD", 301, "CA"), login(3, 1, "azureAD", 303, "US"), login(2, 1, "azureAD", 301, "GB"),
			login(1, 1, "onetimepin", 302, "DE"), login(1, 1, "azureAD", 303, "SG"),
			login(1, 0, "onetimepin", 302, "BR"), login(1, 0, "onetimepin", 302, "CA"),
		}
	case strings.Contains(req.Query, "magicTransitTunnelTrafficAdaptiveGroups"):
		for _, d := range []string{"ingress", "egress"} {
			rows = append(rows, obj{"sum": obj{"bits": n(4.8e9), "packets": n(6e5)}, "dimensions": obj{"tunnelName": "hq-ipsec", "direction": d}})
		}
	case strings.Contains(req.Query, "magicTransitTunnelHealthChecksAdaptiveGroups"):
		for i := range 40 {
			state := 1.0
			if i < 2 {
				state = 0.5
			}
			rows = append(rows, obj{"avg": obj{"tunnelState": state}, "dimensions": obj{"tunnelName": "hq-ipsec", "edgeColoName": fmt.Sprintf("colo%02d", i)}})
		}
	default:
		fail("unknown dataset")
		return
	}
	_ = json.NewEncoder(w).Encode(obj{"data": obj{"viewer": obj{"accounts": []obj{{"rows": rows}}}}, "errors": nil})
}
