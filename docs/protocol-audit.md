# Phase C.0 protocol audit

The [MQTT contract](../common/mqtt-v1.md) describes current traffic. This audit records the original Phase C.0 observations and subsequent protocol decisions.

## Position and envelope audit before the v1 freeze

Go rejected every gateway POS and required the direct fix time to equal the envelope time. The Python subscriber admitted gateway POS without equivalent checks. iOS and Android currently send the fix as measured_at, with fix_age_s measured at acceptance. Subtracting that age from the fix time would count it twice. Both consumers now apply the shared coordinate, validity, time and quality checks.

The current SSP encoder and landslided measurement path carry MOT, ENV and HB only. A gateway POS example specifies the MQTT handoff for Phase B.8. It does not assign a serial frame format or establish hardware support. Preserve the MCU tick separately from UTC. A gateway session describes transport and cannot identify the publisher platform. HB flags describe device diagnostics and are usable directly too. Only the explicitly named landslided implementation has a reserved family binding. See the [compatibility matrix and GPS rules](../common/mqtt-v1.md).

## Pre-release revision before the v1 freeze

The deployed gateway omitted `source` in three paths, the measurement serializer (including HB), the timer HEALTH builder and the shared control identity (including the will). Swift declared it on metadata only. The earlier Go decoder guessed iOS for every direct measurement. The Android serializer already includes its family in the common envelope. ESP32 integration is specified by fixtures pending device verification.

This revision requires explicit publisher identity throughout JSON v1. Retained status and metadata remain topic-routed. The gateway clock and sequence rules still follow the gateway envelope. The [cutover checklist](../common/mqtt-v1-cutover.md) covers existing durable records, acknowledgements, retained controls, wills and historical labels. The embedded SSP wire format is unchanged.

## Where existing descriptions can mislead

| Evidence | Consequence |
|---|---|
| The [UART proposal](../uart_implement.md) shows MOT flags 1 and ENV mask 7 with nonzero soil. | Bit 4 by value is required for valid motion. Mask 7 excludes soil. The current [encoder](../Core/Src/ssp.c) zeroes invalid channels and the [gateway](../landslided/landslided/models.py) emits null. Use the [tested vectors](../common/fixtures/ssp_v1.json). Direct publishers can report position with consent. |
| The [gateway guide](../landslided/readme.md) still says Phase A. [Shipped configuration](../landslided/config.toml) enables persistent delivery. | Expect both live and durable envelopes. A deployment that omits storage can send MOT and ENV without record IDs. |
| The [iOS guide](../iosnode/README.md) opens with foreground monitoring. | Foreground is the default. Background operation is optional and can be interrupted. Treat missing windows as unknown. |
| Three diagnostic shapes share one suffix. | Dispatch by message type and envelope fields. HB has a sequence and, on gateway envelopes, top-level health, gateway timer HEALTH has no sequence or data, and direct HEALTH has sequenced data. |
| ENV channels and MOT validity differ by publisher. | Preserve sparse pressure-only ENV, per-channel nulls on the gateway, valid phone acceleration without angles, and invalid windows with a remembered vibration state. Never fill missing values with zero. |

## Node discovery and freshness

Discover a provisional node from any validated topic and matching payload. Key by exact node ID across the broker. Site is optional context and absent from the topic. Assign unique node IDs and distinct MQTT client IDs before deployment. Quarantine conflicting identities rather than silently merging stations. Enforce broker authorization separately from topic validation.

Upsert metadata and status independently. All JSON controls require source. A phone status can omit the session. Retained controls may arrive late or be old, and live delivery of an update can have the retain flag clear. Neither control carries an observation timestamp. Record when each was seen. Keep broker online state, diagnostic freshness and latest valid time per channel separately. An offline will or shutdown leaves history intact. An online announcement alone says nothing about sensor freshness.

Gateway capabilities describe configured paths. Phone capabilities reflect runtime availability and the first announcement can have an empty map. Accept subsequent updates. Missing keys are unknown. A supported sensor can be disabled, stale, unauthorized or failing. Location capability conveys no permission to publish coordinates.

## Identity and replay

| Input | Proposed idempotency rule |
|---|---|
| Durable gateway MOT, ENV or POS | Unique on (node_id, record_id) when present. Retain the session and sequence too. |
| Other sequenced messages | Unique on (node_id, session_id, sequence) within one counter cycle. Include a wrap epoch if retaining multiple cycles. |
| Gateway timer HEALTH | Store as a snapshot with a local receipt ID. Exact repeats may be coalesced by semantic payload including reported_at. No guaranteed source ID exists. |
| Metadata and status | Maintain latest observed state. Repeated announcements are expected. |

Compare decoded payloads on identity collisions. Count matching retries once. Keep a conflict metric and isolate different content for review without overwriting history. Do not use MQTT packet ID, DUP, receive time or a high-water sequence alone for deduplication. Preserve enough identity history to cover retries after pruning.

The [gateway tracker](../landslided/landslided/health.py) creates a new session on process start and suspected MCU restart. The process also gets a separate gateway_session_id. A serial reconnect alone preserves the session. The tracker compares uptime within each kind using HB, valid MOT and ENV with any known valid channel. A backward uptime plus either HB or a backward sequence starts a session. Otherwise duplicate and backward sequences are dropped. Backward means a modular uint32 delta of at least 2^31. Small forward deltas across zero are normal. MCU uptime wraps about every 49.7 days. Session boundaries are estimates and a gateway restart can split one MCU run.

Both publishers share a sequence across their own message kinds. Phone sequences belong to an acquisition session and advance when messages are created. Gaps in one topic can represent other topics, drops or delayed records. Treat UUIDs as opaque. An older session arriving late cannot supersede the current session by arrival order alone.

The [gateway worker](../landslided/landslided/delivery.py) can resend after a crash between broker acknowledgement and deletion. Replay preserves the original gateway and MCU session IDs. The phone can resend from memory. Neither publisher provides a reliable per-record replay flag. A record ID indicates durable handling even on first delivery. Test by delivering the durable fixture twice, then delivering it again after newer diagnostics from another session. Expect one historical row and unchanged current diagnostics.

## Historical time

Store consumer UTC receipt time independently, as the reference subscriber does with observed_at. Keep raw source time, time basis and uptime alongside it.

- Use iOS measured_at for history. It represents the motion window end, pressure sample, location fix or diagnostic time. Check wall-clock jumps against uptime within a session. For POS use fix_at for current age. The transmitted fix_age_s describes acceptance.
- Use trusted or explicitly estimated fix_at for POS across both envelopes. Use gateway received_at as an approximation for other measurement history. Several records from one serial poll can share it. MCU uptime identifies a relative capture tick, including repeated snapshots. ENV combines channels with different sampling times. Timer HEALTH uses reported_at. Exact UTC acquisition time cannot be recovered.
- The [storage clock](../landslided/landslided/storage.py) uses a boot-local sync marker and checks for clock steps. Untrusted records escape age-based expiry. The diagnostics clock_trusted value describes a snapshot and cannot establish trust for an individual historical record. Seven days is not a hard replay limit.

Keep late rows in history. Flag suspect dates and use receipt time as a labeled fallback when needed. Advance latest valid values only on demonstrably newer captures. A repeated capture, backlog or future-dated sample must not restore freshness. Use live diagnostics to corroborate session and recency. Leave current state unknown when ordering is ambiguous.

## Motion events

Separate transmission identity from event identity. The [STM32 tasks](../Core/Src/freertos.c) can send the same window twice with different sequences. Keep both observations if desired, but process a given valid capture once per node, session and extended uptime. Invalid transmissions can repeat the tick with different flags. Keep quality information independently.

Both publishers increment impact_events per qualifying window and vibration_events on transitions into active vibration. Use valid counter deltas in capture order with wrap handling and a fresh baseline per session. A gap may reveal missed counts without revealing their times. Treat the first observed count as a baseline. The phone resets counters on acquisition start and preserves them across MQTT reconnects. For older phone builds without counters, derive candidate impacts per valid window and vibration starts from observed inactive-to-active transitions. Invalid windows establish neither a start nor an end. An active first observation has unknown onset. Neither publisher assigns a shared physical event ID.

## Decisions for C.1

1. Choose broker session persistence, subscription QoS and when to acknowledge relative to SQLite commit. Specify overload and disk-full behavior on the 1 GiB ARM64 VM. Publisher PUBACK alone cannot guarantee backend persistence.
2. Set retention for readings, conflict samples and deduplication keys. Decide how to handle wrap ambiguity, cross-session continuity and timer HEALTH duplicates.
3. Set allowed clock skew, late-arrival policy and freshness limits by channel and deployment mode. Decide whether future versions need per-record clock quality or an MCU boot ID.
4. Define how adjacent impact windows, missing transitions and delayed events affect incident grouping and notifications. Backfill should not trigger live alerts by default.
5. Decide node enrollment, site ownership and who may access or retain position history. Avoid logging raw POS in routine rejection metrics.
