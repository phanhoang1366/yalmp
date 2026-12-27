# Node maintenance and assessment availability

Maintenance marks intentional downtime for one known node. It works with either server build, including nodes outside a site. The service keeps receiving, deduplicating and storing MQTT data. Connectivity, raw freshness, charts, CSV exports and events retain their normal meanings. Reconnection leaves the interval in effect.

## Upgrade and local controls

Back up the SQLite database as described in the [deployment guide](README.md) before opening it with the new binary. The service and CLI both apply migrations through 008 on open. Older binaries require a matching backup. Use the same binary for CLI and service. No additional process or site file is needed for maintenance. The same authorized dashboard accounts can [record experiments](experiments.md).

For the example systemd installation, run the following on the server with the service running and its WAL already open. Adapt SW_DB for a different installation. For a local test database use the same commands without sudo.

```sh
sw_maintenance() {
  sudo env SW_DB=/var/lib/slopewatch/history.db /usr/local/bin/slopewatch maintenance "$@"
}

sw_maintenance start duo-s-01 6h "Battery conservation"
sw_maintenance show duo-s-01
sw_maintenance end duo-s-01
```

Omitting the duration selects six hours. Other choices are `1h`, `12h`, `24h` and `indefinite`. A reason is optional and limited to 160 characters on one line. Every dashboard reader can see it, so leave secrets and personal information out. The CLI prints the active interval as JSON or null. Start on an active node returns the existing interval unchanged. End followed by start changes the duration or reason. End on an inactive node has no effect.

The server keeps a SQLite row per interval with start, optional scheduled expiry, actual end and reason. UTC Unix milliseconds define half-open intervals [start, end). Timed expiry applies at the deadline even across shutdowns. The normal ten-second housekeeping pass or the next change records the scheduled end. Indefinite maintenance requires explicit termination. A writer transaction and a partial unique index prevent concurrent open intervals. Maintenance history survives telemetry pruning.

## Dashboard behavior

The inventory displays the deadline or manual end condition, with actual connectivity underneath. Node details shows the reason and local deadline. Authorized users can start or end maintenance there. Readers see active intervals without write controls. The dashboard refreshes on its ordinary polling schedule and after a change.

The site view summarizes each explicitly configured site. Eligible nodes are those outside maintenance with stationary motion support or a declared or observed soil or plate channel with an applicable profile. Configured and runtime portable modes exclude stationary movement. A configured member awaiting discovery can appear as waiting for data. After discovery, missing capabilities require observation of the relevant stream or channel. A temperature-only node can enter maintenance without becoming eligible for motion, soil or rain assessment. Reporting counts use the existing latest diagnostic and disconnect rules. A reported disconnect excludes live contributions even while a final measurement is still fresh. Recent observations with incomplete diagnostics can still be shown with degraded availability. The broker banner applies independently to the whole dashboard.

| Assessment | Interpretation |
|---|---|
| Paused | Every configured node is in maintenance. |
| Unavailable | No eligible node currently contributes a usable assessment measurement. |
| Degraded | Some measurements are available, with missing capabilities, incomplete movement data or incomplete reporting. |
| Available | Eligible nodes report and the current assessment inputs are present. Longer windows still have their own coverage requirements. |

These states describe data availability only. A configured environmental source under maintenance can leave motion working but the site degraded. The optional last valid measurement time comes from retained valid fields on eligible nodes since deployment or maintenance ended. The server has no log of past dashboard evaluations. Node details preserves per-feature coverage, missing history, baseline requirements and invalid measurements.

During maintenance, live site calculations omit that node. After maintenance the [live soil window](soil.md) requires five new eligible observations. The historical comparison remains available across the interval. You can inspect raw measurements, view historical inclination and [establish a baseline](assessment.md) during the interval. Maintenance by itself leaves the baseline intact. On relocation, reset the reference before moving the instrument, update the installation ID, restart with the revised sites file, collect a clean stationary interval and set a fresh reference. Ordinary portable-mode invalidation still applies.

After maintenance, the live calculation starts with observations at or after the end time. Waiting for a new sample and rebuilding sufficient window coverage can take time. The first post-interval cumulative counters establish a fresh origin per session. Plate confirmation starts again without carrying test wetness into the live assessment. Raw and historical C.2 calculations continue to include all stored samples, so they can temporarily differ from the live assessment. Late telemetry is filtered by the existing source clock, including gateway reception time for STM32. The system cannot recover an earlier physical capture time absent from the protocol.

Maintenance supplies no evidence of recovery. Starting, ending or expiring an interval never clears an existing warning. While the entire site is paused, an administrator can explicitly [reset an elevated warning to UNASSESSED](warning-dashboard.md#reset-a-warning-during-maintenance). [Operational notifications](notifications.md) about missing evidence or complete site telemetry loss are suppressed during maintenance. Confirmed transitions from other eligible evidence retain their normal notification policy.

## Optional browser writes

By default all HTTP mutations are denied. Existing installations can use the CLI without changing authentication. The [Nginx example](deploy/nginx.conf) authenticates the dashboard with Basic authentication over HTTPS and strips Authorization. The optional setup lets Go authorize a named subset of those authenticated users. Use individual Nginx accounts. Keep the backend on loopback and protect every path with the same HTTPS virtual host and authentication. Do not enable this setup behind an anonymous, shared-account or untrusted proxy.

1. Choose the exact public HTTPS origin without a trailing slash. Generate a private 32-byte random secret on the host, for example with `openssl rand -hex 32`. Store the following in the root-owned mode 0600 service environment file, replacing the placeholder with the generated 64 hex characters. The server rejects partial configuration. Use comma-separated case-sensitive account names containing only letters, digits, dots, underscores or hyphens.

   ```ini
   SW_ADMIN_ORIGIN=https://monitor.example.org
   SW_ADMIN_USERS=operator
   SW_PROXY_SECRET=<private value>
   ```

2. Create `/etc/nginx/slopewatch-proxy-secret.conf` readable only by the Nginx configuration owner, normally root with mode 0600. Put the same private value in it.

   ```nginx
   proxy_set_header X-Slopewatch-Proxy "<private value>";
   ```

3. Enable the two commented maintenance lines in the authenticated location in [nginx.conf](deploy/nginx.conf). They set `X-Slopewatch-User` from `$remote_user` and include the private file. Overwrite both headers on **every** route to this backend, including system and maintenance. Keep the existing Authorization stripping, no caching and frame restrictions. For a nonstandard HTTPS port forward the exact public Host including that port. Keep the secret out of source control, web assets, browser requests, logs and published configuration dumps.
4. Validate with `sudo nginx -t`, reload Nginx and restart slopewatch. Verify anonymous requests get 401, a regular account sees `can_manage_maintenance: false` from `/api/v1/system`, and an authorized account sees true. Verify start and end on a test node. Direct requests to Go without the authenticated proxy headers must get 403 on PUT and DELETE. To disable browser writes remove all three environment settings, restart and remove the optional Nginx directives. Existing intervals remain in effect.

The Go handler requires a loopback peer, exact public host, matching proxy secret and allowed user. Both write methods also require an exact HTTPS Origin and `X-Slopewatch-Action: maintenance` and pass through Go's [cross-origin request check](https://pkg.go.dev/net/http#CrossOriginProtection.Check). Do not enable cross-origin access. See the Nginx references for [proxy header replacement](https://nginx.org/en/docs/http/ngx_http_proxy_module.html#proxy_set_header) and [authenticated user names](https://nginx.org/en/docs/http/ngx_http_core_module.html#var_remote_user).

## Read and write contracts

* `GET /api/v1/nodes` adds maintenance to each inventory row. `GET /api/v1/nodes/{id}/maintenance` returns the active interval or null. Unknown nodes return 404.
* `PUT /api/v1/nodes/{id}/maintenance` expects application/json with an explicit duration and optional reason, for example `{"duration":"6h","reason":"Battery conservation"}`. The body limit is 2 KiB. The response includes the active record and an ETag based on its interval ID.
* `DELETE /api/v1/nodes/{id}/maintenance` returns null. The dashboard supplies If-Match with the quoted interval ID to avoid ending a newer interval. A mismatched active interval returns 412.
* `GET /api/v1/sites` adds summaries keyed by site ID and eligibility and contribution flags per member. The eligible count includes temporarily disconnected sensors. Active maintenance suppresses live feature values. Raw diagnostics remain available via nodes.

Run `go test -run Maintenance .` for deterministic server cases. The [browser test](web/check-maintenance.mjs) writes to an isolated synthetic preview and simulates Nginx using a Playwright route. Use a new SW_DEMO database generated as in the [local guide](README.md), set SW_DB to the same path, use the example sites and calibration files, an unreachable broker and loopback SW_LISTEN. Set SW_URL to the loopback HTTP URL with trailing slash, SW_ADMIN_ORIGIN to `https://monitor.example.test`, SW_ADMIN_USERS to `operator` and a disposable SW_PROXY_SECRET. Run the dashboard binary and `node web/check-maintenance.mjs` with those settings. Never run this against deployed data.
