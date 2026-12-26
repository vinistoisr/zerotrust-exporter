# Zero Trust Exporter

A Prometheus exporter for Cloudflare Zero Trust, with dashboards and alerts included.

Cloudflare's own [Prometheus exporter](https://github.com/cloudflare/cloudflare-prometheus-exporter) covers zones, Workers and Magic Transit. This one covers the Zero Trust side, so you can run both.

![The Overview dashboard: problems to fix, where devices connect, and activity](docs/dashboard.png)

> **How v2 was tested:** in December 2026, against one live account with one connected Linux device. Totals for Gateway DNS, web and network traffic matched Cloudflare's own figures, and device, posture and DEX web test results came through. Not yet seen with real data: Magic WAN and user risk scores, which need Cloudflare's Enterprise plan, DEX traceroutes, browser isolation, shadow IT, private network traffic and Logpush. Those are checked against simulated data only.

## What you can see

- **Tunnels:** healthy, degraded, down or inactive, with connections, replicas, private network traffic and `cloudflared` versions that are out of support
- **Devices:** how many are connected and from where, latency and packet loss, and posture check results. With `PERSONAL_DATA` on, also who is connected and when each device was last seen
- **Users:** seats in use, so you can see when you are close to your plan's limit
- **Access:** logins by result, country, application and identity provider, and applications anyone can bypass
- **Expiry dates:** service tokens, mTLS, SAML and Gateway certificates, and the exporter's own token
- **Gateway:** DNS queries, HTTP requests and network sessions, allowed and blocked, by category, location and policy, plus browser isolation and policy speed
- **Shadow IT:** applications people use, by review status
- **DEX:** HTTP and traceroute test results, including the slowest 5% of devices
- **Security:** CASB findings, users by risk level, and changes made to your Cloudflare account
- **Logpush:** uploads delivered, retried and lost
- **Magic WAN:** tunnel health, traffic and connector heartbeats

See [docs/METRICS.md](docs/METRICS.md) for every metric.

## Dashboards

Four Grafana dashboards are included. They link to each other. The Overview is at the top of this page. Select an image to enlarge it. All of them show demo data.

<table>
  <tr>
    <td width="50%" valign="top"><b>Connectivity:</b> tunnels, device connection quality, DEX and Magic WAN<br><br><a href="docs/connectivity.png"><img src="docs/connectivity.png" alt="Connectivity dashboard: tunnel status, connector versions, device latency and packet loss"></a></td>
    <td width="50%" valign="top"><b>Security:</b> logins, blocked traffic, posture, shadow IT and account changes<br><br><a href="docs/security.png"><img src="docs/security.png" alt="Security dashboard: logins on a map, failed logins, expiring tokens and blocked DNS queries"></a></td>
  </tr>
  <tr>
    <td valign="top"><b>Exporter:</b> collector health and API use<br><br><a href="docs/exporter.png"><img src="docs/exporter.png" alt="Exporter dashboard: the state of each collector and Cloudflare API calls"></a></td>
    <td valign="top"><b>Status page:</b> built into the exporter, no Grafana needed<br><br><a href="docs/status.png"><img src="docs/status.png" alt="Status page: each collector with its state and last refresh"></a></td>
  </tr>
</table>

Changes to your Zero Trust settings are marked on every graph. The mark appears about 5 to 10 minutes after the change, because Cloudflare reports it late.

There are also [15 alert rules](examples/alerts.yml) for problems such as a tunnel going down, a token about to expire, or a rise in failed logins.

## Try it without an account

Demo mode serves made-up data. This starts the exporter with Prometheus, Grafana and four ready-made dashboards:

```sh
git clone https://github.com/vinistoisr/zerotrust-exporter.git
cd zerotrust-exporter
DEMO=true docker compose up --build
```

In PowerShell, use `$env:DEMO="true"; docker compose up --build`.

Open http://localhost:3000 and sign in with `admin` / `admin`.

## Set it up

### 1. Create a token

[Open Cloudflare with the permissions filled in](https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22teams%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22argotunnel%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22account_analytics%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22account_settings%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=Zero%20Trust%20Exporter), check them against this table, choose your account and create the token.

| Account permission | Access | Used for |
| --- | --- | --- |
| Zero Trust | Read | Devices, posture, users, Access, Gateway policies, DEX, CASB |
| Cloudflare Tunnel | Read | Tunnels |
| Account Analytics | Read | Logins, Gateway activity, shadow IT, connection quality, account changes, Logpush, Magic WAN |
| Account Settings | Read | Optional: finds your account, so you can leave out `ACCOUNT_ID` |
| Magic WAN | Read | Optional: connector heartbeats |
| Zero Trust: PII | Read | Optional: users by risk level |

Every permission is read-only. Anything the token cannot read, or your plan does not include, is skipped, and the rest still works.

### 2. Check it

```sh
docker run --rm -e API_KEY=your_token ghcr.io/vinistoisr/zerotrust-exporter:2 check
```

This lists each collector with its result, and names the permission it needs if one is missing. If it cannot find your account, add `-e ACCOUNT_ID=your_account_id`. The ID is the 32-character code after `dash.cloudflare.com/` in your browser's address bar.

### 3. Run it

```sh
docker run -d --name zerotrust-exporter -p 9184:9184 -e API_KEY=your_token ghcr.io/vinistoisr/zerotrust-exporter:2
```

Or, for the full stack, copy `.env.example` to `.env`, add your token and run `docker compose up --build`.

Without Docker, download a binary from the [releases page](https://github.com/vinistoisr/zerotrust-exporter/releases) or run `go install github.com/vinistoisr/zerotrust-exporter/v2@latest`.

### 4. Connect Prometheus and Grafana

```yaml
scrape_configs:
  - job_name: zerotrust
    static_configs:
      - targets: ["localhost:9184"]
```

Import the files in [examples/grafana/dashboards](examples/grafana/dashboards) into Grafana. They were made with Grafana 13. To change them, edit and run [build.py](examples/grafana/build.py). For alerts, add [examples/alerts.yml](examples/alerts.yml) to Prometheus.

http://localhost:9184 shows the state of each collector.

## Settings

Set these as environment variables, or as flags in lower case with dashes, such as `-device-health`.

| Variable | Default | Description |
| --- | --- | --- |
| `API_KEY` | | Cloudflare API token. `CLOUDFLARE_API_TOKEN` also works. Required unless `DEMO` is on. |
| `API_KEY_FILE` | | Read the token from this file instead, for Docker or Kubernetes secrets |
| `ACCOUNT_ID` | found automatically | Needed if the token cannot list accounts, or can list more than one. Separate several with commas. |
| `TUNNELS`, `DEVICES`, `USERS`, `ACCESS`, `GATEWAY`, `DEX`, `CASB`, `RISK`, `AUDIT`, `LOGPUSH` | `true` | Turn a group of collectors on or off. `GATEWAY` includes shadow IT and browser isolation, and `AUDIT` counts changes to your account. |
| `MWAN` | `false` | Collect Magic WAN |
| `PERSONAL_DATA` | `false` | Include series that name individual users and devices, and internet providers. Otherwise only totals are exported. Setting `DEVICES` or `USERS` to `true` also turns this on, as in v1, unless this is `false`. On in the demo. |
| `DEVICE_HEALTH` | `false` | Add CPU, memory, disk, battery and Wi-Fi for each connected device. Needs `PERSONAL_DATA`. |
| `INTERVAL` | `60s` | How often to refresh fast-changing data. Slower data uses a multiple of this. |
| `ANALYTICS_DELAY` | `5m` | How far behind now to read analytics, which take time to fill in |
| `INTERFACE`, `PORT` | all, `9184` | Where to listen |
| `DEBUG` | `false` | Log more detail |
| `DEMO` | `false` | Serve made-up data |

The flags for `API_KEY` and `ACCOUNT_ID` are `-apikey` and `-accountid`. Prefer the variable for the token, because other users of the machine can see flags.

## Good to know

- **Metrics can identify people.** User emails and device names are left out unless you set `PERSONAL_DATA=true`, or turn on `DEVICES` or `USERS` yourself. v2.0.0 included them by default. The exporter has no login, so keep port 9184 private either way.
- **Scrapes are instant.** Cloudflare is polled in the background, so scraping more often does not use more of your API limit. If a collector keeps failing, its metrics are removed after three missed refreshes (five minutes at the least) instead of showing old values.
- **Activity counts are estimates on busy accounts,** because Cloudflare samples its analytics. They start from zero when the exporter restarts, so use `rate()` or `increase()`.
- **Several accounts work with one token.** Every series then gets an `account` label. With more than four, data is refreshed less often to stay within Cloudflare's limits.

## Upgrading from v1

v1 settings and metric names still work. See [docs/UPGRADING.md](docs/UPGRADING.md) for what changed.

## Contributing

Issues and pull requests are welcome. Run `go test ./...` before you send one, and `go run . -list-metrics > docs/METRICS.md` if you change a metric. The dashboards are made by `examples/grafana/build.py`, so change that file and run it.

v2 builds on ideas from [@maniack](https://github.com/maniack), whose pull request introduced Magic WAN metrics and fixed several crashes, and [@ferrandinand](https://github.com/ferrandinand), whose fork introduced the smaller non-root Docker image and the newer devices endpoint.

## License

MIT. See [LICENSE](LICENSE).
