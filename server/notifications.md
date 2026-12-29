# Experimental Discord notifications · C.3.3.0

Both SlopeWatch builds support one outgoing Discord webhook. The embedded build includes controls under **System → Notifications**. The default is silent. This is a laboratory demonstration. Scores and warning levels have no validated probability or public safety interpretation.

## Upgrade on Ubuntu 24.04 ARM64

1. Keep Mosquitto running and preserve the subscriber ID. Stop the SlopeWatch service and back up the old executable and state directory consistently, including SQLite WAL files. Follow the [systemd installation](README.md#operate-on-ubuntu-arm64). Run one service per database. Both binaries and CLI commands automatically apply [migration 008](migrations/008.sql) when opening the database. It creates an empty outbox and small episode and rate-limit checkpoints. Existing warning transitions, experiments and measurements are untouched.
2. Start with the existing shadow profile and `SW_NOTIFICATION_MODE=disabled`. After installing the binary, use `sudo systemctl restart slopewatch`. Check MQTT, the last successful evaluation and Notifications on System. The service needs no new listening port. For rollback, stop the service and restore both the matching pre-upgrade backup and executable. Schema 7 builds refuse schema 8. Account for readings since backup. Restoring older outbox state could repeat a message. Start a restored system with delivery disabled.
3. For a local test set `SW_NOTIFICATION_MODE=dry-run` in `/etc/slopewatch/slopewatch.env` and restart. This works without a webhook or Internet access. Sign in through the existing [Nginx administrator setup](maintenance.md). Select **Record test preview**, open **Recent notifications** and inspect the test. Optionally run a controlled experiment. Its template ID is included when the action falls inside a recorded run. Names, notes, coordinates and raw packets from the experiment are omitted. Site display names and contributing station IDs are visible to recipients.
4. For external testing, create a private, ordinary Discord text channel restricted to the intended laboratory audience. In **Server Settings → Integrations → Webhooks**, create an incoming webhook for that channel and copy its URL. See [Discord’s setup guide](https://support.discord.com/hc/en-us/articles/228383668-Intro-to-Webhooks). The URL authorizes posting. Keep it out of command lines, screenshots, chat, source control and support logs.
5. Use `sudoedit /etc/slopewatch/slopewatch.env`. Keep the file root-owned with mode 0600. Set `SW_DISCORD_WEBHOOK_URL` to the full copied HTTPS endpoint. To make the site title clickable, optionally set `SW_DASHBOARD_URL` to the public HTTPS origin, for example `https://monitor.example.org`. Leave it unset to omit the link. Use the standard `discord.com/api/webhooks/<id>/<token>` or `discord.com/api/v10/webhooks/<id>/<token>` path with no query, fragment, port or credentials in the host. SlopeWatch adds `wait=true`. Use a dedicated text channel since forum and media threads need additional parameters. HTTPS certificate verification is mandatory. Redirects are refused.
6. Copy the [laboratory warning profile](deploy/warning.laboratory-v1.json) or your existing matching profile to a new file readable by the service. Change its `"mode"` to `"experimental"`, increment the profile version and set `SW_WARNING_PROFILE` to that file. Preserve thresholds, timers and scoring profile identity. A profile change resets candidate progress under the existing [warning rules](warnings.md). Leave dry-run selected and verify the configuration first.
7. When ready to send real messages, set `SW_NOTIFICATION_MODE=enabled` and restart. Verify **Experimental mode** and the Discord delivery notice. Select **Send test notification** once. Confirm the matching notification number (for example, `#13`) in the private channel and the **Accepted by Discord** status in System. The test does not change a baseline, experiment, score, candidate or warning. The ordinary service user needs outbound DNS and HTTPS access to Discord.
8. To stop delivery set `SW_NOTIFICATION_MODE=disabled` and restart. This keeps retained history and suppresses unfinished requests on startup. A request already sent may still succeed. For rotation or suspected exposure revoke the old webhook in Discord, configure a replacement and repeat the checks. A changed webhook ID or token prevents pending messages from reaching the replacement. Changing a webhook’s channel inside Discord without changing its URL is undetectable. Create a separate webhook when changing destinations.

## Operating modes

| Warning profile | Notification mode | Result |
|---|---|---|
| shadow or experimental | disabled (default) | No new intents, tests or delivery |
| shadow or experimental | dry-run | Local previews only, including admin tests |
| shadow | enabled | Configuration error |
| experimental | enabled | External delivery with a valid webhook |

The warning profile defaults to shadow. `SW_NOTIFICATION_PROVIDER` defaults to `discord` and accepts only that value. Settings are read at service start. Supplied URLs are validated even when idle. Only enabled mode constructs an HTTP sender. Disabling or switching to local preview suppresses pending external work. Re-enabling starts with future decisions. Dry-run rows remain local. Starting a laboratory run changes neither gate.

| Environment setting | Default | Purpose |
|---|---|---|
| `SW_NOTIFICATION_MIN_LEVEL` | `warning` | `watch`, `warning` or `critical`. Applies to transition destinations except return to NORMAL. |
| `SW_NOTIFICATION_MAX_AGE_S` | `900` | Delivery window in seconds, 30–86400. Shortening applies to outstanding work. Increasing it cannot revive expired work. |
| `SW_NOTIFICATION_RETAINED` | `false` | Report a retained WARNING or CRITICAL with missing original sources. |
| `SW_NOTIFICATION_RESTORED` | `false` | Report restoration of original supporting observations during that warning. |
| `SW_NOTIFICATION_LOSS_S` | `0` | Zero disables site telemetry loss notices. Otherwise use 1–86400 seconds, for example 120. |

## Event selection

The warning evaluator is the only decision maker. On a new confirmed transition the existing writer saves the warning event, checkpoint and eligible intent in one SQLite transaction. A failed local transaction publishes no partial state. Discord is outside this transaction. The worker reads a compact, frozen decision summary. The standard API still exposes the original full transition. No startup scan, MQTT retry, individual impact, candidate update or retrospective analysis creates an escalation.

By default WARNING and CRITICAL escalations qualify, including direct entry from UNASSESSED. CRITICAL → WARNING is a recovery in progress. WATCH destinations are optional. Initial NORMAL and a WATCH-only episode with WATCH delivery off generate nothing. NORMAL closes the episode. In enabled mode the worker requires a recorded Discord acceptance of an escalation in the same episode and destination before sending a recovery. A dry run uses local escalation intent. A new transition supersedes earlier pending site messages even when the new level is below the configured minimum.

Operational notices are optional and separate. Missing original evidence must block recovery of an unsupported elevated warning for 15 seconds. Restoration requires 15 seconds with those sources available and no changed reference or calibration blocker. This says nothing about physical recovery. For complete loss, the summary must have eligible stations, a prior valid observation, zero reporting stations and unavailable measurements for the configured delay. The episode resets after 15 seconds of renewed reporting and measurements. A never-observed site, a site under maintenance or individual-node downtime alone does not qualify. Maintenance suppresses these operational notices conservatively across the site. A new sustained outage can qualify after maintenance. Confirmed episode flags survive restart. Unconfirmed timers restart after interruptions. An unavailable evaluator cannot report its own outage.

An [administrative reset](warnings.md#administrative-reset) closes the site episode without sending a recovery or restoration. The reset suppresses queued messages and retries for the site. A request already sent to Discord can still be accepted and its receipt retained. The next qualifying escalation starts a separate episode.

## Reading the Discord message

The title gives the resulting level and site. Orange still means WARNING after CRITICAL → WARNING, yellow means WATCH after WARNING → WATCH and green means NORMAL after WATCH → NORMAL. CRITICAL is red, UNASSESSED grey and tests blue. **Recovering** marks a confirmed step down. **Recovered** means a confirmed return to NORMAL. The initial NORMAL assessment stays silent. The footer identifies experimental monitoring, site and notification number. The native timestamp is the recorded decision time, including on retries. The title links to `/#site/<id>` only when the queued snapshot contains a dashboard link.

- **Sustained inclination** shows the confirming instrument, which can differ from the node selected for scoring. The threshold comes from the matching warning policy saved with that decision. Minimum hold is the configured requirement from the confirmed candidate. Its actual credited duration remains in the decision history.
- **Progressive movement** shows inclination, trend and the shorter regression rate where available. Both rates are in degrees per minute. The decision records no separate short-term angle change.
- **Score rules** rank positive weighted contributions. Relative soil moisture and wetting trend can contribute separately. Soil, surface wetness and vibration have no independent trigger. The formatter carries recorded provisional and soil range qualifications. Vibration activity is the measured share of active time. The warning snapshot has no RMS or peak reading for that feature.
- **Recovery** uses the recorded inclination, trend and complete SAI when available. The evaluator confirms the release conditions. A low score alone cannot confirm recovery or establish safety.
- **Assessment** distinguishes a complete SAI from unscaled observed points. Coverage measures available scoring weight. Even 100% coverage can have degraded evidence. The index is an experimental score, never a landslide probability. Source labels identify the displayed readings only. A retained warning can list missing evidence separately.

New rows freeze selected labels, values, qualifications and sources inside the existing notification JSON. Older rows keep their recorded reason and plain measurement lines, including any original source labels. Missing thresholds, durations or other context stay absent. No migration, historical recalculation or fresh sensor lookup is needed. Decision IDs, policy and scoring versions, supporting timestamps, original evidence and delivery receipts remain in the audit records. Dry-run previews are plain text.

## Manual presentation check

1. In dry-run mode, use **System → Notifications → Record test preview**. Confirm a test receipt without readings or a warning event. Compare the [example webhook bodies](testdata/discord-examples.json) with the expected field order.
2. For an authorized test in the private laboratory channel, use the enabled-mode procedure above and **Send test notification**. Verify the blue test title, original time, matching `#` number and absence of sensor values or mentions. A test alone never exercises a warning transition.
3. With controlled laboratory input, observe a confirmed inclination escalation and recovery. For the complete sequence set `SW_NOTIFICATION_MIN_LEVEL=watch` before the run. Check the actual policy and credited time in Site assessment. Allow Discord to accept the escalation before expecting a recovery. Confirm the CRITICAL → WARNING step stays orange and that only the confirmed NORMAL step says **Recovered**. Check the assessment link when configured.
4. Check a narrow phone screen and desktop in both themes. Each inline field should make sense when stacked. Compare the quality line and source IDs with the original decision, including partial coverage or degraded measurements. For a delayed delivery, compare the native timestamp to the original event and the delivery time to its System receipt.

Run `go test -count=1 -run '^Test(Discord|Notification)' .` from `server/` to exercise formatting, old snapshots, retries, and local HTTP delivery. These tests use no external webhook. The formatter follows Discord’s [embed limits](https://docs.discord.com/developers/resources/message#embed-object-embed-limits) and [mention controls](https://docs.discord.com/developers/resources/message#allowed-mentions-object).

## Delivery and inspection

The worker runs inside the service. It checks the oldest outstanding record per site and persists an attempt before HTTP. Requests time out after 10 s. A temporary failure permits up to six retries with base delays of 5, 15, 30, 60, 120 and 300 s plus up to 20% jitter. A longer Discord rate-limit delay takes priority across this destination, including after restart. Network errors, timeouts, 5xx and unconfirmed responses retry within the age and attempt limits. Redirects and permanent 4xx errors fail without repeated requests. Old or superseded work gets an explicit disposition. A delayed embed is marked after 30 s and always includes the original timestamp. A newer decision can prevent a retry but cannot retract an HTTP request already in flight.

The guarantee is durable at-least-once attempts within this policy. If Discord accepts a request before a crash or lost response, retrying can duplicate the post. A failure saving a known outcome retries the SQLite write locally. Use the stable notification number in the footer to recognize duplicates. System retains the corresponding decision number. Success means Discord returned a message ID. It cannot confirm phone delivery or human receipt. See the [execution response](https://docs.discord.com/developers/resources/webhook#execute-webhook), [rate limits](https://docs.discord.com/developers/topics/rate-limits) and [embed limits](https://docs.discord.com/developers/resources/message#embed-object-embed-limits). The [synthetic payloads](testdata/discord-examples.json) cover two direct escalations with partial evidence, all three recovery steps and a connectivity test. Mention parsing is disabled.

- **System → Notifications** and `GET /api/v1/notifications` show mode, destination presence, counts, last acceptance and failed attempt, plus up to 25 recent previews and outcomes. Expand a transition in Site for its own receipt. Missing receipts can mean a filtered transition, disabled notifications, earlier software or expired history.
- The administrator button uses `POST /api/v1/notifications/test` with JSON `{"request_id":"<lowercase UUID>","mode":"dry-run"}` or the explicit enabled mode, trusted proxy headers, same origin and `X-Slopewatch-Action: notification-test`. Repeating an ID returns its existing receipt. New tests are limited to one per 30 seconds across administrators. Refresh after a configuration change.
- Terminal records are pruned by creation time after `SW_DAYS` (default 30 days), subject to the [episode exception](#recovery-receipts-and-retention). Warning transitions have independent retention. SQLite stores a destination fingerprint. Neither the webhook credential nor provider error bodies are recorded.

### Recovery receipts and retention

Audit F08 reproduced when an accepted escalation aged out before a later recovery. C.4.1.2 preserves one delivered escalation per site, episode and destination for as long as needed. The episode ID is the transition ID of the first qualifying escalation. Subsequent escalations share that ID. Any accepted escalation in that episode suffices. A queued job, attempt, failure, test, dry run or historical warning decision cannot authorize a live recovery.

* The newest accepted escalation survives ordinary pruning while the episode is open, including retained warnings, maintenance and intermediate reductions. With the default minimum, CRITICAL → WARNING can send a recovery, WARNING → WATCH sends nothing and WATCH → NORMAL can still send the final recovery.
* The transaction queuing the final recovery closes the checkpoint. Pending, sending and retrying recoveries independently protect the receipt. Once the episode is closed and no such work remains, the receipt ages out normally, including after failure, suppression or expiry. An administrative reset ends the episode without a recovery. Removing a whole site can leave its open checkpoint and one receipt until the site returns and closes or the destination changes.
* Selection and deletion share one SQLite statement, limited to 1,000 deletions per pass. The writer serializes cleanup with transition, claim and outcome commits. Discord requests run outside those transactions. Restart and retry use the same saved acceptance independently of measurement and warning history.
* The fingerprint identifies the webhook ID and token. Rotating either, disabling notifications or switching to dry run retires the old live authorization. Re-enabling starts fresh. Moving the same webhook to a different channel without changing its credentials is undetectable to the server.

This change is prospective and needs no migration on schema 8. If all accepted receipts were already pruned, the worker suppresses a recovery with `No accepted escalation for this episode` unless a further qualifying escalation succeeds in that episode. There is no reliable reconstruction from warning history. For a rehearsal, use dry run to inspect presentation and the mocked retention tests to verify acceptance and retry behavior.

### Troubleshooting

| Symptom | Check |
|---|---|
| Startup rejects configuration | Check both mode settings, dashboard origin and copied URL format. Inspect `journalctl -u slopewatch` without printing the environment. |
| Test control missing | Verify delivery mode and the authenticated Nginx user and secret forwarding. A direct loopback request lacks those headers. |
| Retry pending | Check outbound DNS, trusted system certificates, HTTPS access, clock and rate-limit delay. Wait for the existing attempt. |
| Webhook unavailable or revoked | Check Discord channel and webhook access. Rotate a revoked or exposed URL. |
| Suppressed or expired | Inspect the event time, newer site decisions, earlier accepted escalation, mode and destination changes. Re-enabling never republishes history. |
| SQLite failures | Check storage health, free space and the one-service-per-database requirement. Verify warning and MQTT write counters too. |
