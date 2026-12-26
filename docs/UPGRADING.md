# Upgrading from v1

Your v1 environment variables, flags and dashboards keep working. What changes:

## More is collected by default

Tunnels, devices, users and DEX were off unless you turned them on. They are now on, along with Access, Gateway, CASB, user risk, account changes and Logpush. Turn any of them off with, for example, `GATEWAY=false`. A collector your token has no permission for is skipped and reported, and does not affect the others.

User emails and device names are left out unless you ask for them. If you already set `DEVICES=true` or `USERS=true`, they are included, as in v1. Otherwise, set `PERSONAL_DATA=true` to add them, or `PERSONAL_DATA=false` to always leave them out.

**v2.0.0 was different:** it included them by default. If you started with v2.0.0 and want to keep them, set `PERSONAL_DATA=true` when you update.

## Metrics

| v1 | v2 |
| --- | --- |
| `zerotrust_tunnels_up` | Same, plus a `type` label. Now updates after the first scrape. |
| `zerotrust_devices_up` | Same labels. A device's series now disappears when it disconnects. |
| `zerotrust_users_up` | Same labels. A user's series now disappears when their devices disconnect. |
| `zerotrust_dex_test_1h_avg_ms`, `zerotrust_traceroute_*` | Same. They now update after the first scrape. |
| `zerotrust_exporter_up` | Always 1. Use `zerotrust_exporter_collector_up` to alert on collection problems. |
| Scrape duration histogram | Removed, as scrapes no longer call Cloudflare. Use `zerotrust_exporter_collector_duration_seconds`. |

In v1, most values were fixed at the first scrape until the exporter restarted. Expect graphs that used to be flat to start moving.

## Dashboard

`examples/grafana.json` is replaced by four dashboards in `examples/grafana/dashboards`. Your copy of the old dashboard still works.

## Docker

- The image runs the exporter directly, as a non-root user, and contains no shell. If you override the command, pass flags only: `docker run ... ghcr.io/vinistoisr/zerotrust-exporter:2 -debug`.
- `latest` now follows releases. It used to follow every change to the main branch, which is now tagged `main`.

## Go

The module path is now `github.com/vinistoisr/zerotrust-exporter/v2`.
