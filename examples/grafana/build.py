#!/usr/bin/env python3
"""Generates the dashboards in the dashboards folder.

Run it from anywhere, with no arguments. It needs only Python 3. Change this file
rather than the JSON, so the dashboards keep the same look, filters and links.
"""
import json
import pathlib
import re

OUT = pathlib.Path(__file__).parent / "dashboards"
DS = {"type": "prometheus", "uid": "${datasource}"}
# Colors that stay distinguishable with color blindness on dark and light themes.
BLUE, ORANGE, AQUA, YELLOW, MAGENTA = "#338ced", "#e76624", "#00a888", "#d28e05", "#e24d8b"
GOOD, WARN, BAD, GRAY = "green", "orange", "red", "#8a8a8a"
DAY = 86400


def q(expr):
    """Adds the account and instance filters to every metric in a query."""
    f = 'account=~"$account",instance=~"$instance"'

    def add(m):
        labels = m.group(2)
        if labels is None:
            return "%s{%s}" % (m.group(1), f)
        return "%s{%s%s}" % (m.group(1), labels[1:-1] + ("," if labels != "{}" else ""), f)

    return re.sub(r"\b(zerotrust_[a-z0-9_]+)(\{[^}]*\})?", add, expr)


def steps(*pairs):
    return {"mode": "absolute", "steps": [{"value": v, "color": c} for v, c in pairs]}


def fixed(c):
    return {"mode": "fixed", "fixedColor": c}


def color(name, c):
    return {"matcher": {"id": "byName", "options": name}, "properties": [{"id": "color", "value": fixed(c)}]}


class Dashboard:
    def __init__(self, uid, title, description):
        self.uid, self.title, self.description = uid, title, description
        self.panels, self.id, self.x, self.y, self.h, self.folded = [], 0, 0, 0, 0, None
        self.column = None  # set to stack the next panels below each other

    def row(self, title, collapsed=False):
        self._newline()
        self.id += 1
        row = {"id": self.id, "type": "row", "title": title, "collapsed": collapsed,
               "gridPos": {"x": 0, "y": self.y, "w": 24, "h": 1}, "panels": []}
        self.panels.append(row)
        self.folded = row["panels"] if collapsed else None
        self.y += 1

    def _newline(self):
        self.y += self.h
        self.x = self.h = 0

    def add(self, kind, title, targets, w, h, desc="", unit=None, defaults=None, options=None,
            overrides=None, transforms=None, link=None, empty=None):
        column = self.column
        if column:
            self.x, self.y = column
        elif self.x + w > 24:
            self._newline()
        self.id += 1
        d = {"color": fixed(BLUE)}
        d.update(defaults or {})
        if unit:
            d["unit"] = unit
        if empty:
            d["noValue"] = empty
        p = {
            "id": self.id, "type": kind, "title": title, "description": desc, "datasource": DS,
            "gridPos": {"x": self.x, "y": self.y, "w": w, "h": h},
            "targets": [dict({"refId": chr(65 + i), "datasource": DS, "expr": q(t[0]), "legendFormat": t[1]},
                             **(t[2] if len(t) > 2 else {})) for i, t in enumerate(targets)],
            "fieldConfig": {"defaults": d, "overrides": overrides or []}, "options": options or {},
        }
        if transforms:
            p["transformations"] = transforms
        if link:
            p["links"] = [{"title": link[0], "url": "/d/%s?${__url_time_range}&${account:queryparam}" % link[1]}]
        (self.panels if self.folded is None else self.folded).append(p)
        if column:
            self.column = (self.x, self.y + h)
            return
        self.x += w
        self.h = max(self.h, h)

    def stat(self, title, expr, desc, unit=None, th=None, w=4, h=4, decimals=None, trend=True, background=False, link=None, empty="No data"):
        d = {"color": {"mode": "thresholds"}, "thresholds": th} if th else {"color": fixed(BLUE)}
        if decimals is not None:
            d["decimals"] = decimals
        self.add("stat", title, [(expr, "")], w, h, desc, unit, d,
                 {"colorMode": "background" if background else "value", "graphMode": "area" if trend else "none",
                  "justifyMode": "center", "reduceOptions": {"calcs": ["lastNotNull"]}}, link=link, empty=empty)

    def graph(self, title, targets, w, desc="", unit="short", h=8, overrides=None, extra=None, palette=False,
              stack=False, legend=True, empty=None):
        d = {"custom": {"lineWidth": 2, "fillOpacity": 35 if stack else 12, "gradientMode": "opacity",
                        "lineInterpolation": "smooth", "showPoints": "never", "spanNulls": 180000,
                        "stacking": {"mode": "normal" if stack else "none"}, "axisSoftMin": 0}}
        if palette:
            d["color"] = {"mode": "palette-classic-by-name"}
        d.update(extra or {})
        self.add("timeseries", title, targets, w, h, desc, unit, d,
                 {"legend": {"showLegend": legend, "displayMode": "list", "placement": "bottom"},
                  "tooltip": {"mode": "multi", "sort": "desc"}}, overrides, empty=empty)

    def bars(self, title, expr, label, w, desc="", unit="short", h=8, extra=None, overrides=None, top=None, empty=None, mode="gradient"):
        if top:
            expr = "topk(%d, %s)" % (top, expr)
        self.add("bargauge", title, [("sort_desc(%s)" % expr, "{{%s}}" % label, {"instant": True})], w, h, desc, unit,
                 dict({"min": 0, "displayName": "${__field.labels.%s}" % label}, **(extra or {})),
                 {"orientation": "horizontal", "displayMode": mode, "showUnfilled": True, "valueMode": "text",
                  "namePlacement": "left", "sizing": "manual", "maxVizHeight": 34, "minVizHeight": 14,
                  "text": {"titleSize": 12, "valueSize": 16}, "reduceOptions": {"calcs": ["lastNotNull"]}},
                 overrides, empty=empty)

    def states(self, title, expr, legend, w, h, mapping, desc="", show="auto"):
        options = {str(v): {"text": t, "color": c, "index": i} for i, (v, t, c) in enumerate(mapping)}
        self.add("state-timeline", title, [(expr, legend)], w, h, desc, None,
                 {"color": fixed(GRAY), "mappings": [{"type": "value", "options": options}],
                  "custom": {"lineWidth": 0, "fillOpacity": 85}},
                 {"mergeValues": True, "showValue": show, "rowHeight": 0.85,
                  "legend": {"showLegend": True, "placement": "bottom", "displayMode": "list"},
                  "tooltip": {"mode": "single"}})

    def map(self, title, expr, label, gazetteer, w, h, c, desc="", empty=None):
        """A world map drawn from files that ship with Grafana, so it calls no outside service."""
        self.add("geomap", title, [(expr, "", {"instant": True, "format": "table"})], w, h, desc, None,
                 {"color": fixed(c)},
                 {"view": {"id": "coords", "lat": 30, "lon": -20, "zoom": 1.6, "allLayers": True},
                  "controls": {"showZoom": True, "mouseWheelZoom": False, "showAttribution": False},
                  "tooltip": {"mode": "details"},
                  "basemap": {"type": "geojson", "name": "World", "config": {
                      "src": "public/maps/countries.geojson", "rules": [],
                      "style": {"color": {"fixed": "#7f8c9b"}, "opacity": 0.18, "size": {"fixed": 1}, "lineWidth": 1}}},
                  "layers": [{"type": "markers", "name": title, "tooltip": True,
                              "location": {"mode": "lookup", "lookup": label, "gazetteer": "public/gazetteer/" + gazetteer},
                              "config": {"showLegend": False, "style": {
                                  "color": {"fixed": c}, "opacity": 0.55, "lineWidth": 1,
                                  "size": {"field": "Value", "fixed": 8, "min": 6, "max": 30},
                                  "symbol": {"fixed": "img/icons/marker/circle.svg", "mode": "fixed"},
                                  "text": {"field": label, "mode": "field", "fixed": ""},
                                  "textConfig": {"fontSize": 12, "offsetX": 0, "offsetY": 0,
                                                 "textAlign": "center", "textBaseline": "middle"}}}}]},
                 empty=empty)

    def table(self, title, targets, w, h, columns, desc="", overrides=None, sort=None, empty=None):
        """columns maps each label to its heading, in order. Other labels are hidden."""
        self.add("table", title, [(e, "", {"instant": True, "format": "table"}) for e in targets], w, h, desc, None,
                 {"color": fixed("text"), "custom": {"filterable": False}},
                 {"cellHeight": "sm", "sortBy": [{"displayName": n, "desc": False} for n in sort or []]}, overrides,
                 [{"id": "filterFieldsByName", "options": {"include": {"names": list(columns)}}},
                  {"id": "organize", "options": {"indexByName": {k: i for i, k in enumerate(columns)},
                                                 "renameByName": columns}}], empty=empty)

    def write(self):
        def variable(name, label, metric_label):
            query = "label_values(zerotrust_exporter_collector_up, %s)" % metric_label
            return {"name": name, "label": label, "type": "query", "datasource": DS, "query": {"query": query, "refId": name},
                    "definition": query, "refresh": 2, "sort": 1, "multi": True, "includeAll": True, "allValue": ".*",
                    "current": {"text": ["All"], "value": ["$__all"]}, "hide": 0}

        changes = ('sum by (product, action) (increase(zerotrust_account_audit_events_total{action!="view",'
                   'product=~"access.*|gateway.*|cfd_tunnel|teamnet|warp.*|device.*|dlp.*|casb.*|dex.*|magic.*"}[2m])) > 0')
        doc = {
            "uid": self.uid, "title": self.title, "description": self.description,
            "tags": ["cloudflare", "zerotrust-exporter"], "schemaVersion": 39, "version": 1, "editable": True,
            "graphTooltip": 1, "refresh": "1m", "time": {"from": "now-6h", "to": "now"}, "timezone": "",
            "links": [{"type": "dashboards", "tags": ["zerotrust-exporter"], "title": "Zero Trust", "asDropdown": False,
                       "includeVars": True, "keepTime": True, "targetBlank": False}],
            "annotations": {"list": [{
                "name": "Changes", "enable": True, "hide": False, "iconColor": MAGENTA, "datasource": DS,
                "expr": q(changes), "step": "60s", "titleFormat": "{{action}} {{product}}",
                "textFormat": "Someone changed Zero Trust settings. See the Cloudflare audit log.", "useValueForTime": False}]},
            "templating": {"list": [
                {"name": "datasource", "label": "Data source", "type": "datasource", "query": "prometheus", "refresh": 1,
                 "hide": 0, "current": {}},
                variable("account", "Account", "account"), variable("instance", "Exporter", "instance")]},
            "panels": self.panels,
        }
        path = OUT / (self.uid.replace("zerotrust-", "") + ".json")
        path.write_text(json.dumps(doc, indent=2) + "\n", encoding="utf-8", newline="\n")


ACTIVITY = "Sampled by Cloudflare on busy accounts, so treat as an estimate."
TUNNEL_STATE = ('max by (name) (zerotrust_tunnel_status{status="healthy"} * 3 or zerotrust_tunnel_status{status="degraded"} * 2 '
                'or zerotrust_tunnel_status{status="down"})')
TUNNEL_STATES = [(3, "Healthy", GOOD), (2, "Degraded", WARN), (1, "Down", BAD), (0, "Never used", GRAY)]


def set_label(expr, name, value):
    return 'label_replace(%s, "%s", "%s", "", "")' % (expr, name, value)


def copy_label(expr, to, source, template="$1"):
    return 'label_replace(%s, "%s", "%s", "%s", "(.+)")' % (expr, to, template, source)


def expiries():
    """Every expiry date, as seconds left, with a kind and a name."""
    out = []
    for metric, kind, name in [
        ("zerotrust_access_service_token_expiry_timestamp_seconds", "Service token", None),
        ("zerotrust_access_mtls_certificate_expiry_timestamp_seconds", "mTLS certificate", None),
        ("zerotrust_access_saml_certificate_expiry_timestamp_seconds", "SAML certificate", "id"),
        ("zerotrust_gateway_certificate_expiry_timestamp_seconds", "Gateway certificate", "id"),
        ("zerotrust_exporter_api_token_expiry_timestamp_seconds", "API token", ""),
    ]:
        e = set_label("%s - time()" % metric, "kind", kind)
        if name == "":
            e = set_label(e, "name", "This exporter")
        elif name:
            e = copy_label(e, "name", name)
        out.append(e)
    return " or ".join(out)


def attention():
    """One row for everything that someone should look at."""
    rows = [
        ("critical", copy_label('zerotrust_tunnel_status{status=~"down"} == 1', "item", "name"), "Tunnel is down"),
        ("warning", copy_label('zerotrust_tunnel_status{status="degraded"} == 1', "item", "name"), "Tunnel is degraded"),
        ("warning", copy_label("(%s) <= 0" % expiries(), "item", "name"), "Has expired. Delete it if nothing uses it"),
        ("critical", copy_label("(%s) > 0 < %d" % (expiries(), 7 * DAY), "item", "name"), "Expires within 7 days"),
        ("warning", copy_label("(%s) >= %d < %d" % (expiries(), 7 * DAY, 30 * DAY), "item", "name"), "Expires within 30 days"),
        ("critical", copy_label("zerotrust_access_service_token_leak_reported == 1", "item", "name"), "Service token secret was leaked"),
        ("critical", set_label("zerotrust_global_disconnect == 1", "item", "All devices"), "Disconnected by the account-wide switch"),
        ("critical", copy_label('sum by (job_id) (increase(zerotrust_logpush_uploads_total{result="lost"}[1h])) > 0', "item", "job_id", "Logpush job $1"), "Logs were lost in the last hour"),
        ("critical", copy_label('sum by (severity) (zerotrust_casb_active_findings{severity=~"high|critical"}) > 0', "item", "severity", "CASB, $1 severity"), "Findings are open"),
        ("warning", copy_label('sum by (rule) (zerotrust_device_posture_devices{result="fail"}) > 0', "item", "rule"), "Devices fail this posture check"),
        ("warning", copy_label("zerotrust_access_application_bypass == 1", "item", "name"), "Anyone can bypass Access to this app"),
        ("warning", copy_label("time() - zerotrust_tunnel_connector_release_timestamp_seconds > %d" % (365 * DAY), "item", "name"), "cloudflared is over a year old, so unsupported"),
        ("warning", copy_label("zerotrust_gateway_rule_warning == 1", "item", "name"), "Gateway policy is misconfigured"),
        ("warning", copy_label("zerotrust_exporter_collector_up == 0 unless zerotrust_exporter_collector_permission_denied == 1", "item", "collector"), "Exporter cannot collect this data"),
    ]
    return " or ".join("group by (severity, issue, item) (%s)" % set_label(set_label(e, "severity", sev), "issue", text)
                       for sev, e, text in rows)


SEVERITY = [{"matcher": {"id": "byName", "options": "Severity"}, "properties": [
    {"id": "custom.width", "value": 90},
    {"id": "custom.cellOptions", "value": {"type": "color-background", "mode": "basic"}},
    {"id": "mappings", "value": [{"type": "value", "options": {
        "critical": {"text": "Critical", "color": BAD, "index": 0}, "warning": {"text": "Warning", "color": WARN, "index": 1}}}]}]},
    {"matcher": {"id": "byName", "options": "What"}, "properties": [{"id": "custom.width", "value": 190}]}]


def overview():
    d = Dashboard("zerotrust-overview", "Zero Trust: Overview", "What needs attention, and how much Zero Trust is being used.")
    problems = steps((None, GOOD), (1, BAD))
    d.stat("Tunnel problems", '(count(zerotrust_tunnel_status{status=~"down|degraded"} == 1) or vector(0))',
           "Tunnels that are down or degraded.", th=problems, background=True, trend=False, link=("Connectivity", "zerotrust-connectivity"))
    d.stat("Next expiry", "min((%s) > 0)" % expiries(), "Time until the next token or certificate expires. Expired ones are listed below.", "s",
           steps((None, BAD), (7 * DAY, WARN), (30 * DAY, GOOD)), decimals=0, trend=False, background=True,
           link=("Security", "zerotrust-security"), empty="None")
    d.stat("Collectors failing", "(count(zerotrust_exporter_collector_up == 0 unless zerotrust_exporter_collector_permission_denied == 1) or vector(0))",
           "Collectors that should work but do not. Those your token or plan does not cover are not counted.",
           th=steps((None, GOOD), (1, WARN)), background=True, trend=False, link=("Exporter", "zerotrust-exporter"))
    d.stat("Connected devices", 'sum(zerotrust_devices_by_status{status="connected"})', "Devices connected in the last 10 minutes.",
           link=("Connectivity", "zerotrust-connectivity"))
    d.stat("DNS blocked", 'sum(increase(zerotrust_gateway_dns_queries_total{action="blocked"}[1h])) / (sum(increase(zerotrust_gateway_dns_queries_total[1h])) > 0)',
           "Share of DNS queries blocked in the hour before each point.", "percentunit", decimals=1, link=("Security", "zerotrust-security"), empty="None")
    d.stat("Seats used", 'sum(zerotrust_seats_used{type="any"})', "Users holding an Access or Gateway seat.")
    d.table("Needs attention", [attention()], 12, 11, {"severity": "Severity", "item": "What", "issue": "Why"},
            "Everything the exporter can see that someone should look at.", SEVERITY, ["Severity"], "Nothing needs attention")
    d.map("Where devices connect", "sum by (colo) (zerotrust_devices_by_colo)", "colo", "airports.geojson", 12, 11, BLUE,
          "Cloudflare data centers your devices are connected to. Bigger circles have more devices.", "No connected devices")
    d.graph("DNS queries", [('sum by (action) (rate(zerotrust_gateway_dns_queries_total[5m]))', "{{action}}")], 8, ACTIVITY, "reqps",
            stack=True, palette=True, empty="No DNS queries through Gateway", overrides=[color("allowed", BLUE), color("blocked", ORANGE), color("overridden", AQUA)])
    d.graph("Logins", [('sum by (result) (increase(zerotrust_access_logins_total[1h]))', "{{result}}")], 8,
            "Access logins in the hour before each point.", stack=True, palette=True, empty="No logins since the exporter started",
            overrides=[color("success", BLUE), color("failure", ORANGE)])
    d.graph("Private network traffic", [("sum by (protocol) (rate(zerotrust_private_network_bytes_total[5m])) * 8", "{{protocol}}")], 8,
            "Traffic through Cloudflare Tunnel. " + ACTIVITY, "bps", stack=True, palette=True, empty="No traffic from devices to private networks",
            overrides=[color("tcp", BLUE), color("udp", AQUA)])
    d.states("Tunnel status", TUNNEL_STATE, "{{name}}", 24, 7, TUNNEL_STATES)
    d.write()


def connectivity():
    d = Dashboard("zerotrust-connectivity", "Zero Trust: Connectivity", "Tunnels, devices, test results and Magic WAN.")
    d.row("Tunnels")
    d.states("Tunnel status", TUNNEL_STATE, "{{name}}", 16, 9, TUNNEL_STATES)
    d.bars("Connections per tunnel", "sum by (name) (zerotrust_tunnel_connections)", "name", 8, "cloudflared normally keeps four per replica.", h=9, top=15)
    age = "(time() - max by (name, version) (zerotrust_tunnel_connector_release_timestamp_seconds))"
    d.table("Connector versions", [age], 12, 7, {"name": "Tunnel", "version": "Version", "Value": "Age"},
            "Cloudflare supports cloudflared for one year after release.",
            [{"matcher": {"id": "byName", "options": "Age"}, "properties": [
                {"id": "unit", "value": "s"}, {"id": "decimals", "value": 0}, {"id": "color", "value": {"mode": "thresholds"}},
                {"id": "thresholds", "value": steps((None, GOOD), (270 * DAY, WARN), (365 * DAY, BAD))},
                {"id": "custom.cellOptions", "value": {"type": "color-text"}}]}], empty="No connectors")
    d.graph("Private network traffic", [("sum by (on_ramp, protocol) (rate(zerotrust_private_network_bytes_total[5m])) * 8", "{{on_ramp}} {{protocol}}")],
            12, ACTIVITY, "bps", h=7, palette=True, empty="No traffic from devices to private networks")
    d.row("Devices")
    d.graph("Devices", [("sum by (status) (zerotrust_devices_by_status)", "{{status}}")], 12, "Devices seen in the 10 minutes before each point.",
            palette=True, overrides=[color("connected", BLUE), color("disconnected", GRAY)])
    d.map("Where devices connect", "sum by (colo) (zerotrust_devices_by_colo)", "colo", "airports.geojson", 12, 8, BLUE, empty="No connected devices")
    quant = [("0.5", "Typical (median)", BLUE), ("0.95", "Slowest 5%", ORANGE), ("0.99", "Slowest 1%", MAGENTA)]
    lines = [('max(%s{quantile="' + v + '"})', n) for v, n, _ in quant]
    colors = [color(n, c) for _, n, c in quant]
    d.graph("Connection latency", [(e % "zerotrust_devices_tunnel_latency_ms", n) for e, n in lines], 12,
            "Handshake time between devices and Cloudflare.", "ms", overrides=colors, empty="No connected devices")
    worst = [("0.5", "Typical (median)", BLUE), ("0.95", "Worst 5%", ORANGE), ("0.99", "Worst 1%", MAGENTA)]
    d.graph("Packet loss", [('max(zerotrust_devices_tunnel_loss_percent{quantile="%s"})' % v, n) for v, n, _ in worst], 12,
            "Loss between devices and Cloudflare, as estimated by the device client.", "percent", overrides=[color(n, c) for _, n, c in worst], empty="No connected devices")
    d.bars("Platform", "sum by (platform) (zerotrust_devices_by_platform)", "platform", 6, empty="None")
    d.bars("Client version", "sum by (version) (zerotrust_devices_by_version)", "version", 6, top=10, empty="None")
    d.bars("Connection", "sum by (type) (zerotrust_devices_by_connection_type)", "type", 6, empty="None")
    d.bars("Internet provider", "sum by (isp) (zerotrust_devices_by_isp)", "isp", 6, "Hidden when PERSONAL_DATA is false.", top=10, empty="None")
    d.row("Digital Experience Monitoring")
    d.graph("HTTP test fetch time, slowest 5%", [('max by (test_name) (zerotrust_dex_http_fetch_quantile_ms{quantile="0.95"})', "{{test_name}}")], 12,
            "Across every device that ran the test.", "ms", palette=True, empty="No HTTP test results")
    d.graph("Traceroute round-trip time, slowest 5%", [('max by (test_name) (zerotrust_dex_traceroute_rtt_quantile_ms{quantile="0.95"})', "{{test_name}}")], 12,
            "Across every device that ran the test.", "ms", palette=True, empty="No traceroute test results")
    d.graph("Test availability", [("zerotrust_dex_http_availability_percent", "{{test_name}}"), ("zerotrust_traceroute_availability", "{{test_name}}")], 12,
            unit="percent", palette=True, extra={"max": 100}, empty="No test results")
    d.graph("Packet loss on traceroute tests", [("zerotrust_traceroute_packet_loss", "{{test_name}}")], 12, unit="percent", palette=True, empty="No traceroute test results")
    d.row("Magic WAN", collapsed=True)
    none = "No data. Needs MWAN=true and a plan with Magic WAN."
    d.graph("Tunnel traffic", [("sum by (name, direction) (rate(zerotrust_magic_wan_tunnel_bytes_total[5m])) * 8", "{{name}} {{direction}}")], 12, unit="bps", palette=True, empty=none)
    d.graph("Tunnel health", [("zerotrust_magic_wan_tunnel_health", "{{name}}")], 12, "Average across data centers: 1 healthy, 0.5 degraded, 0 down.",
            palette=True, extra={"max": 1}, empty=none)
    d.write()


def security():
    d = Dashboard("zerotrust-security", "Zero Trust: Security", "Access, Gateway, device posture, shadow IT and changes to your account.")
    d.row("Access")
    d.map("Logins by country, last 24 hours", 'sum by (country) (increase(zerotrust_access_logins_by_country_total[24h])) > 0', "country", "countries.json", 12, 11, AQUA,
          "Where people sign in from, including failed attempts.", "No logins")
    d.graph("Logins", [('sum by (result) (increase(zerotrust_access_logins_total[1h]))', "{{result}}")], 12, "Logins in the hour before each point.", h=11, empty="No logins since the exporter started",
            stack=True, palette=True, overrides=[color("success", BLUE), color("failure", ORANGE)])
    d.bars("Failed logins by country, last 24 hours", 'sum by (country) (increase(zerotrust_access_logins_by_country_total{result="failure"}[24h])) > 0', "country", 8,
           extra={"decimals": 0, "color": fixed(ORANGE)}, top=10, empty="No failed logins")
    d.bars("Failed logins by application, last 24 hours",
           'sum by (name) (increase(zerotrust_access_logins_total{result="failure"}[24h]) * on (account, instance, app_id) group_left (name) zerotrust_access_application_info) > 0',
           "name", 8, extra={"decimals": 0, "color": fixed(ORANGE)}, top=10, empty="No failed logins")
    d.table("Expiring tokens and certificates", [expiries()], 8, 8, {"kind": "Kind", "name": "Name", "Value": "Time left"}, sort=["Time left"],
            overrides=[{"matcher": {"id": "byName", "options": "Time left"}, "properties": [
                {"id": "unit", "value": "s"}, {"id": "decimals", "value": 0}, {"id": "color", "value": {"mode": "thresholds"}},
                {"id": "thresholds", "value": steps((None, BAD), (7 * DAY, WARN), (30 * DAY, GOOD))},
                {"id": "custom.width", "value": 100}, {"id": "custom.cellOptions", "value": {"type": "color-text"}}]}], empty="Nothing expires")
    d.row("Gateway")
    d.graph("DNS queries blocked, by policy", [('sum by (policy) (rate(zerotrust_gateway_dns_queries_total{action="blocked"}[5m]))', "{{policy}}")], 12, ACTIVITY, "reqps", palette=True, stack=True, empty="Nothing blocked")
    d.graph("HTTP requests blocked or isolated", [('sum by (action) (rate(zerotrust_gateway_http_requests_total{action!="allow"}[5m]))', "{{action}}")], 12, ACTIVITY, "reqps",
            palette=True, stack=True, empty="Nothing blocked or isolated", overrides=[color("block", ORANGE), color("isolate", BLUE)])
    d.bars("Blocked categories, last 24 hours", 'sum by (category) (increase(zerotrust_gateway_dns_queries_by_category_total{action="blocked"}[24h])) > 0', "category", 8,
           "A query can be in several categories.", "locale", extra={"decimals": 0, "color": fixed(ORANGE)}, top=10, empty="Nothing blocked")
    d.bars("DNS queries by location, last 24 hours", 'sum by (location) (increase(zerotrust_gateway_dns_queries_by_location_total[24h])) > 0', "location", 8, unit="locale", extra={"decimals": 0}, top=10, empty="No DNS queries")
    d.graph("DNS policy evaluation time", [('max(zerotrust_gateway_dns_policy_latency_ms{quantile="0.5"})', "Typical (median)"), ('max(zerotrust_gateway_dns_policy_latency_ms{quantile="0.95"})', "Slowest 5%")],
            8, unit="ms", empty="No DNS queries", overrides=[color("Typical (median)", BLUE), color("Slowest 5%", ORANGE)])
    d.row("Devices, apps and data")
    share = 'sum by (rule) (zerotrust_device_posture_devices{result="pass"}) / (sum by (rule) (zerotrust_device_posture_devices) > 0)'
    d.bars("Devices passing each posture check", share, "rule", 8, "Latest result from each device in the last 24 hours.", "percentunit",
           extra={"max": 1, "decimals": 0, "color": {"mode": "thresholds"}, "thresholds": steps((None, BAD), (0.8, WARN), (0.95, GOOD))}, empty="No posture results", mode="basic")
    status = [color("approved", GOOD), color("in review", WARN), color("unapproved", BAD), color("unreviewed", GRAY)]
    d.bars("Applications in use, by review status", "sum by (status) (zerotrust_shadow_it_applications)", "status", 8,
           "Applications Gateway saw in the last 24 hours. Review them in Cloudflare to approve or reject.", overrides=status, empty="No applications seen")
    d.graph("Isolated browser actions", [('sum by (type, decision) (increase(zerotrust_browser_isolation_actions_total[1h]))', "{{type}}: {{decision}}")], 8, "In the hour before each point.",
            palette=True, empty="No isolated browsing")
    severity = [color("critical", BAD), color("high", BAD), color("medium", WARN), color("low", YELLOW)]
    d.bars("Open CASB findings", "sum by (severity) (zerotrust_casb_active_findings)", "severity", 8, "Misconfigurations in connected SaaS and cloud apps.", overrides=severity, empty="No findings")
    d.bars("Users by risk level", "sum by (level) (zerotrust_risk_users)", "level", 8, overrides=severity, empty="No data. Needs the Zero Trust: PII permission.")
    d.graph("Account changes", [('sum by (product) (increase(zerotrust_account_audit_events_total{action!="view"}[1h])) > 0', "{{product}}")], 8,
            "Settings changed anywhere in your Cloudflare account, in the hour before each point.", palette=True, stack=True, empty="No changes")
    d.write()


def exporter():
    d = Dashboard("zerotrust-exporter", "Zero Trust: Exporter", "Whether the exporter itself is healthy.")
    d.stat("Collectors working", "count(zerotrust_exporter_collector_up == 1) / count(zerotrust_exporter_collector_up unless zerotrust_exporter_collector_permission_denied == 1)",
           "Of those your token and plan allow.", "percentunit", steps((None, BAD), (0.9, WARN), (1, GOOD)), w=6, decimals=0, background=True, trend=False)
    d.stat("Skipped", "(count(zerotrust_exporter_collector_permission_denied == 1) or vector(0))", "Collectors your token or plan does not cover. Run the check command to see why.",
           w=6, trend=False)
    d.stat("API budget used", "max(increase(zerotrust_exporter_api_calls_total[5m])) / 1200", "Share of Cloudflare's limit of 1,200 calls every five minutes.", "percentunit",
           steps((None, GOOD), (0.5, WARN), (0.8, BAD)), w=6, decimals=1)
    d.stat("Rate limited, last hour", "(sum(increase(zerotrust_exporter_api_rate_limited_total[1h])) or vector(0))", "Calls Cloudflare refused. Raise INTERVAL if this is not zero.",
           th=steps((None, GOOD), (1, BAD)), w=6, decimals=0)
    d.states("Collectors", "zerotrust_exporter_collector_up + 2 * zerotrust_exporter_collector_permission_denied", "{{collector}}", 14, 20,
             [(1, "Working", GOOD), (0, "Failing", BAD), (2, "Skipped", GRAY)], show="never")
    d.column = (14, 4)
    d.graph("API calls per five minutes", [("increase(zerotrust_exporter_api_calls_total[5m])", "Calls"), ("increase(zerotrust_exporter_api_errors_total[5m])", "Errors")], 10, h=7,
            overrides=[color("Calls", BLUE), color("Errors", ORANGE)])
    d.bars("Slowest collectors", "max by (collector) (zerotrust_exporter_collector_duration_seconds)", "collector", 10, unit="s", h=7, top=8, extra={"decimals": 2})
    d.bars("Time since last success", "max by (collector) (time() - zerotrust_exporter_collector_last_success_timestamp_seconds)", "collector", 10,
           "Slow-changing data is refreshed every 10 minutes by default.", "s", h=6, top=6, extra={"decimals": 0})
    d.write()


if __name__ == "__main__":
    OUT.mkdir(exist_ok=True)
    for build in (overview, connectivity, security, exporter):
        build()
