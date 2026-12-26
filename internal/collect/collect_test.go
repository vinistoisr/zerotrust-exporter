package collect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/cloudflare"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/fakecf"
	"github.com/vinistoisr/zerotrust-exporter/v2/internal/metrics"
)

type fixture struct {
	t    *testing.T
	fake *fakecf.Server
	c    *cloudflare.Client
	s    *Scheduler
	now  time.Time
}

func newFixture(t *testing.T, change func(*Options)) *fixture {
	t.Helper()
	f := &fixture{t: t, fake: fakecf.New(fakecf.Token), now: time.Date(2026, 12, 24, 12, 0, 30, 0, time.UTC)}
	f.fake.Now = func() time.Time { return f.now }
	srv := httptest.NewServer(f.fake)
	t.Cleanup(srv.Close)
	opt := Options{Enabled: func(string) bool { return true }, Interval: time.Minute,
		AnalyticsDelay: 5 * time.Minute, PersonalData: true, Now: func() time.Time { return f.now }}
	if change != nil {
		change(&opt)
	}
	f.c = cloudflare.New(fakecf.Token, fakecf.AccountID, srv.URL, "test")
	f.s = NewScheduler("", Tasks(f.c, opt))
	return f
}

// run runs the named tasks, or all of them.
func (f *fixture) run(names ...string) {
	f.t.Helper()
	found := 0
	for _, task := range f.s.tasks {
		if len(names) == 0 || slices.Contains(names, task.Name) {
			f.s.runTask(context.Background(), task)
			found++
		}
	}
	if len(names) > 0 && found != len(names) {
		f.t.Fatalf("ran %d of %v", found, names)
	}
}

// scrape returns every exported series as name{labels} -> value.
func (f *fixture) scrape() map[string]float64 {
	f.t.Helper()
	reg := prometheus.NewRegistry()
	Register(reg, f.c, "test", []*Scheduler{f.s})
	fams, err := reg.Gather()
	if err != nil {
		f.t.Fatalf("gather: %v", err)
	}
	out := map[string]float64{}
	for _, fam := range fams {
		for _, m := range fam.Metric {
			var ls []string
			for _, l := range m.Label {
				ls = append(ls, l.GetName()+"="+l.GetValue())
			}
			out[fam.GetName()+"{"+strings.Join(ls, ",")+"}"] = m.GetGauge().GetValue() + m.GetCounter().GetValue()
		}
	}
	return out
}

func (f *fixture) want(series string, v float64) {
	f.t.Helper()
	got, ok := f.scrape()[series]
	if !ok || got != v {
		f.t.Errorf("%s = %v (present %v), want %v", series, got, ok, v)
	}
}

func (f *fixture) count(prefix string) (n int) {
	for k := range f.scrape() {
		if strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

func serveTunnel(status string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		fakecf.OK(w, []map[string]any{{"id": "a", "name": "office", "status": status}}, nil)
	}
}

func TestEveryCollectorWorks(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.DeviceHealth = true })
	f.now = f.now.Add(15 * time.Minute) // when the fake "branch" tunnel is down
	f.run()
	for _, st := range f.s.States() {
		if st.Err != nil || st.Series == 0 {
			t.Errorf("%s: %d series, error %v", st.Name, st.Series, st.Err)
		}
	}
	got := f.scrape()
	for _, d := range metrics.All() {
		found := false
		for k := range got {
			found = found || strings.HasPrefix(k, d.Name+"{")
		}
		if !found {
			t.Errorf("%s is defined but never exported", d.Name)
		}
	}
}

// v1 kept every gauge at its first value until restart.
func TestValuesChangeBetweenRuns(t *testing.T) {
	f := newFixture(t, nil)
	const series = "zerotrust_tunnels_up{id=a,name=office,type=cloudflared}"
	f.fake.Override("cfd_tunnel", serveTunnel("healthy"))
	f.run("tunnels_cloudflared")
	f.want(series, 1)
	f.fake.Override("cfd_tunnel", serveTunnel("down"))
	f.run("tunnels_cloudflared")
	f.want(series, 0)
	f.want("zerotrust_tunnel_status{id=a,name=office,status=down,type=cloudflared}", 1)

	f.fake.Override("cfd_tunnel", func(w http.ResponseWriter, _ *http.Request) { fakecf.OK(w, []any{}, nil) })
	f.run("tunnels_cloudflared")
	if n := f.count("zerotrust_tunnels_up{"); n != 0 {
		t.Errorf("a deleted tunnel still has %d series", n)
	}
}

// v1 crashed on names containing a double quote.
// Cloudflare sends transport as a number, which the simulated data once hid.
func TestNetworkTransportNames(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("/graphql", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":{"viewer":{"accounts":[{"rows":[
			{"count":3,"dimensions":{"action":"allow","transport":0}},
			{"count":2,"dimensions":{"action":"allow","transport":1}},
			{"count":4,"dimensions":{"action":"allow","transport":2}},
			{"count":1,"dimensions":{"action":"block","transport":9}}]}]}}}`))
	})
	f.run("gateway_network")
	for _, l := range []string{"action=allow,transport=tcp", "action=allow,transport=quic", "action=allow,transport=udp", "action=block,transport=code_9"} {
		if f.count("zerotrust_gateway_network_sessions_total{"+l) != 1 {
			t.Errorf("no series for %s", l)
		}
	}
}

func TestHiddenCountryIsLeftBlank(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("/graphql", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":{"viewer":{"accounts":[{"rows":[{"dimensions":{"deviceId":"a","status":"connected","ispIPv4Aso":"Example ISP","ispIPv4Country":"REDACTED"}}]}]}}}`))
	})
	f.run("devices_connection")
	f.want("zerotrust_devices_by_isp{country=,isp=Example ISP}", 1)
}

// A test that only failed has no timings; zero would look like a fast result.
func TestFailedDexTestHasNoTiming(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("/graphql", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":{"viewer":{"accounts":[{"rows":[{"uniq":{"deviceIds":1},"dimensions":{"testId":"00000000-0000-4000-8000-000000000701"},
			"quantiles":{"resourceFetchTimeMsP50":null,"resourceFetchTimeMsP95":null,"resourceFetchTimeMsP99":null}}]}]}}}`))
	})
	f.run("dex_fleet")
	if f.count("zerotrust_dex_test_devices{") != 1 || f.count("zerotrust_dex_http_fetch_quantile_ms{") != 0 {
		t.Errorf("a failed test must be counted without a timing: %v", f.scrape())
	}
}

func TestAwkwardNames(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("cfd_tunnel", func(w http.ResponseWriter, _ *http.Request) {
		fakecf.OK(w, []map[string]any{
			{"id": "a", "name": "Bob's 15\" \\ laptop\n{x}", "status": "healthy"},
			{"id": "a", "name": "Bob's 15\" \\ laptop\n{x} ", "status": "healthy"}, // same after trimming
		}, nil)
	})
	f.run("tunnels_cloudflared")
	if n := f.count("zerotrust_tunnels_up{"); n != 1 {
		t.Errorf("got %d series, want 1", n)
	}
}

// v1 crashed when the API returned an error.
func TestFailureIsIsolated(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("access/users", func(w http.ResponseWriter, _ *http.Request) { fakecf.Fail(w, 400, 1, "broken") })
	f.fake.Override("gateway/rules", func(w http.ResponseWriter, _ *http.Request) { fakecf.Fail(w, 403, 10000, "Authentication error") })
	f.run("users", "gateway_policies", "tunnels_cloudflared")
	f.want("zerotrust_exporter_collector_up{collector=users}", 0)
	f.want("zerotrust_exporter_collector_permission_denied{collector=users}", 0)
	f.want("zerotrust_exporter_collector_permission_denied{collector=gateway_policies}", 1)
	f.want("zerotrust_exporter_collector_up{collector=tunnels_cloudflared}", 1)
	f.want("zerotrust_exporter_up{}", 1)
}

func TestPanicIsIsolated(t *testing.T) {
	_, err := safeRun(context.Background(), Task{Run: func(context.Context) (*metrics.Batch, error) { panic("boom") }})
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestOldDataIsDroppedAfterRepeatedFailure(t *testing.T) {
	f := newFixture(t, nil)
	f.run("tunnels_cloudflared")
	f.fake.Override("cfd_tunnel", func(w http.ResponseWriter, _ *http.Request) { fakecf.Fail(w, 400, 1, "broken") })
	f.run("tunnels_cloudflared")
	if f.count("zerotrust_tunnels_up{") == 0 {
		t.Error("one failure should not remove the data")
	}
	f.s.states["tunnels_cloudflared"].LastSuccess = time.Now().Add(-time.Hour)
	if f.count("zerotrust_tunnels_up{") != 0 {
		t.Error("hour-old data is still exported")
	}
}

func TestCountersCountEachMinuteOnce(t *testing.T) {
	f := newFixture(t, nil)
	calls := 0
	var windows []string
	f.fake.Override("/graphql", func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 3 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Write([]byte(`{"data":{"viewer":{"accounts":[{"rows":[{"count":10,"dimensions":{"action":"allow"}}]}]}}}`))
	})
	const series = "zerotrust_gateway_http_requests_total{action=allow}"
	f.run("gateway_http")
	f.want(series, 0)     // a new series starts at zero, so increase() sees the first events
	f.run("gateway_http") // no new minutes, so no new query
	f.want(series, 10)
	if calls != 1 {
		t.Fatalf("made %d calls, want 1", calls)
	}
	f.now = f.now.Add(time.Minute)
	f.run("gateway_http")
	f.want(series, 20)
	f.now = f.now.Add(time.Minute)
	f.run("gateway_http") // fails, the window must be retried
	f.want(series, 20)
	f.now = f.now.Add(time.Minute)
	f.run("gateway_http")
	f.want(series, 30)

	for _, r := range f.fake.Requests() {
		i := strings.Index(r.Body, `"from"`)
		windows = append(windows, r.Body[i:])
	}
	last := windows[len(windows)-1]
	if !strings.Contains(last, `"from":"2026-12-24T11:56:00Z"`) || !strings.Contains(last, `"to":"2026-12-24T11:58:00Z"`) {
		t.Errorf("retry window is wrong: %s", last)
	}
}

func TestLongOutageCatchesUpInHourlySteps(t *testing.T) {
	f := newFixture(t, nil)
	f.run("gateway_http")
	f.now = f.now.Add(24 * time.Hour)
	f.run("gateway_http")
	if n := len(f.fake.Requests()); n != 1+6 {
		t.Errorf("made %d queries, want 7", n)
	}
}

func TestPersonalDataOff(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.PersonalData = false; o.DeviceHealth = true })
	f.run()
	for k := range f.scrape() {
		if strings.Contains(k, "@") || strings.Contains(k, "laptop-") {
			t.Errorf("personal data exported: %s", k)
		}
	}
	f.want("zerotrust_users{}", 30)
}

func TestLargeListsAreComplete(t *testing.T) {
	f := newFixture(t, nil)
	f.run("devices_registered")
	total := 0.0
	for k, v := range f.scrape() {
		if strings.HasPrefix(k, "zerotrust_devices_registered{") {
			total += v
		}
	}
	if total != 130 {
		t.Errorf("counted %v devices, want 130 across two pages", total)
	}
}

func TestTasksWithManyCallsRunLessOften(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("cfd_tunnel", func(w http.ResponseWriter, _ *http.Request) {
		fakecf.OK(w, []map[string]any{{"id": "a", "status": "healthy"}}, map[string]any{"total_pages": 100})
	})
	f.run("tunnels_cloudflared")
	if d := f.s.states["tunnels_cloudflared"].delay; d != 150*time.Second {
		t.Errorf("next run in %s, want 2m30s", d)
	}
}

func TestUsersWorkWithoutDevices(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.Enabled = func(g string) bool { return g == "users" } })
	f.run()
	f.want("zerotrust_users{}", 30)
	if len(f.s.tasks) != 2 { // users and api_token
		t.Errorf("%d tasks enabled", len(f.s.tasks))
	}
}

func TestStartRunsEverything(t *testing.T) {
	f := newFixture(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	f.s.Start(ctx)
	deadline := time.Now().Add(20 * time.Second)
	for !f.s.Ready() {
		if time.Now().After(deadline) {
			t.Fatal("not ready in time")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
}

func TestFeatureNotInPlan(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("/graphql", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"data":null,"errors":[{"message":"account 'x' does not have access to the path","extensions":{"code":"authz"}}]}`))
	})
	f.run("magic_wan_health")
	if st := f.s.states["magic_wan_health"]; !st.Unavailable || st.Denied {
		t.Errorf("unavailable %v, denied %v", st.Unavailable, st.Denied)
	}
}

// The live API rejects the parameter names in Cloudflare's published schema.
func TestDexFallsBackToDocumentedParameters(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("dex/traceroute-tests/00000000-0000-4000-8000-000000000702", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("from") == "" {
			fakecf.Fail(w, 400, 11004, "dex.api.parameter.missing")
			return
		}
		fakecf.OK(w, map[string]any{"tracerouteStats": map[string]any{"hopsCount": map[string]any{"slots": []any{map[string]any{"timestamp": "x", "value": 7}}}}}, nil)
	})
	f.run("dex_tests")
	f.want("zerotrust_traceroute_hops{host=1.1.1.1,test_id=00000000-0000-4000-8000-000000000702,test_name=DNS path}", 7)
}

func TestOneBrokenDexTestDoesNotHideTheOthers(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Override("dex/http-tests/00000000-0000-4000-8000-000000000701", func(w http.ResponseWriter, _ *http.Request) { fakecf.Fail(w, 404, 1, "gone") })
	f.run("dex_tests")
	f.want("zerotrust_exporter_collector_up{collector=dex_tests}", 1)
	if f.count("zerotrust_traceroute_rtt{") != 1 {
		t.Error("the working test is missing")
	}
}

// A busy account has more results than the exporter reads for one period.
func TestPostureReadsBusyPeriodsInFull(t *testing.T) {
	f := newFixture(t, nil)
	const devices = 6000
	step := 23 * time.Hour / devices
	start := f.now.Add(-23 * time.Hour)
	f.fake.Override("devices/logs/posture", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		since, _ := time.Parse(time.RFC3339, q.Get("since"))
		until, _ := time.Parse(time.RFC3339, q.Get("until"))
		page, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("per_page"))
		list, skip := []any{}, (page-1)*size
		for i := range devices {
			at := start.Add(time.Duration(i) * step)
			if at.Before(since) || at.After(until) {
				continue
			}
			if skip--; skip >= 0 {
				continue
			}
			if list = append(list, map[string]any{"timestamp": at, "device": map[string]any{"id": strconv.Itoa(i)},
				"posture": map[string]any{"id": "r", "name": "Disk", "type": "disk", "success": true}}); len(list) == size {
				break
			}
		}
		fakecf.OK(w, list, nil)
	})
	f.run("devices_posture")
	f.want("zerotrust_device_posture_devices{result=pass,rule=Disk,type=disk}", devices)
}

func TestPostureKeepsOnlyTheLatestResult(t *testing.T) {
	f := newFixture(t, nil)
	result := func(ok bool) {
		at := f.now.Add(-time.Second).Format(time.RFC3339)
		f.fake.Override("devices/logs/posture", func(w http.ResponseWriter, _ *http.Request) {
			fakecf.OK(w, []map[string]any{{"timestamp": at, "device": map[string]any{"id": "d"},
				"posture": map[string]any{"id": "r", "name": "Disk", "type": "disk", "success": ok}}}, nil)
		})
		f.run("devices_posture")
	}
	result(true)
	f.want("zerotrust_device_posture_devices{result=pass,rule=Disk,type=disk}", 1)
	f.now = f.now.Add(time.Minute)
	result(false)
	f.want("zerotrust_device_posture_devices{result=pass,rule=Disk,type=disk}", 0)
	f.want("zerotrust_device_posture_devices{result=fail,rule=Disk,type=disk}", 1)
	f.now = f.now.Add(25 * time.Hour) // the device has gone
	f.fake.Override("devices/logs/posture", func(w http.ResponseWriter, _ *http.Request) { fakecf.OK(w, []any{}, nil) })
	f.run("devices_posture")
	if n := f.count("zerotrust_device_posture_devices{"); n != 0 {
		t.Errorf("%d series remain for a device not seen for a day", n)
	}
}

func TestDeviceCountedOnceDespiteManyReports(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.AnalyticsDelay = 0 })
	f.run("devices_connection", "devices_connected")
	total := 0.0
	for k, v := range f.scrape() {
		if strings.HasPrefix(k, "zerotrust_devices_by_tunnel_protocol{") {
			total += v
		}
	}
	if n := f.count("zerotrust_devices_up{"); total < float64(n-1) || total > float64(n+1) {
		t.Errorf("%v devices by protocol, %d connected", total, n)
	}
}

func TestAccountLabelOnlyWithSeveralAccounts(t *testing.T) {
	f := newFixture(t, nil)
	f.fake.Accounts["b"] = "Second"
	opt := Options{Enabled: func(g string) bool { return g == "tunnels" }, Interval: time.Minute, Now: f.fake.Now}
	a, b := NewScheduler("Demo", Tasks(f.c, opt)), NewScheduler("Second", Tasks(f.c.ForAccount("b"), opt))
	a.RunOnce(context.Background())
	b.RunOnce(context.Background())
	reg := prometheus.NewRegistry()
	Register(reg, f.c, "test", []*Scheduler{a, b})
	fams, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range fams {
		if fam.GetName() != "zerotrust_tunnel_connections" {
			continue
		}
		seen := map[string]int{}
		for _, m := range fam.Metric {
			for _, l := range m.Label {
				if l.GetName() == "account" {
					seen[l.GetValue()]++
				}
			}
		}
		if seen["Demo"] == 0 || seen["Demo"] != seen["Second"] {
			t.Errorf("series per account: %v", seen)
		}
		return
	}
	t.Error("no tunnel metrics")
}

func TestReleaseMonth(t *testing.T) {
	for v, want := range map[string]string{"2026.11.1": "2026-11-01", "2023.10.0": "2023-10-01", "dev": "", "": "", "1.2.3": "", "2026.13.0": ""} {
		got := ""
		if m := releaseMonth(v); !m.IsZero() {
			got = m.Format("2006-01-02")
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", v, got, want)
		}
	}
}
