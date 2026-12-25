# Recovering MQTT history during an Azure upgrade

Both Linux builds use the same subscriber. Keep the current broker, topic prefix, database and **SW_CLIENT_ID** (default `slopewatch-history`) across upgrades. Only one process may own the ID. Running the dashboard and collector together with that ID will disconnect them in turn. Give inspection tools their own ID.

## First upgrade and subsequent restarts

1. Unpack and verify the new executable before stopping SlopeWatch. Follow the [backup and upgrade steps](README.md#operate-on-ubuntu-arm64) and keep Mosquitto running.
2. Start the new service and confirm `mqtt: true` in the local system endpoint. This requires four QoS 1 grants. The previous clean session cannot supply messages from before this first durable subscription. A new session normally reports `mqtt_session_present: false`.
3. On subsequent restarts, expect `mqtt_session_present: true` after connection. Check that history fills at the original measurement times, the local queue drains, and writes resume. MQTT v1 has no backlog-complete signal. A healthy connection alone cannot prove completeness.

```sh
curl -fsS http://127.0.0.1:8080/api/v1/system | jq '{mqtt,mqtt_session_present,received,stored,duplicates,expired,conflicts,malformed,unsupported,topic_errors,rejected,queue,capacity,mqtt_backpressure,write_retrying,write_failures,connection_errors}'
```

The session flag reports the last successful CONNACK. If unexpectedly false, check for a changed ID or broker, a clean-session connection using this ID, an expired session or lost broker state. An old clean-session binary can erase the queue on rollback. Changing the topic prefix leaves old subscriptions in a persistent session. Plan a cutover to a separate ID and retire the old session once its backlog is handled.

## Mosquitto on the existing VM

These are starting values for the B2pts ARM64 VM. SlopeWatch leaves broker configuration to the operator. Review the installed version, existing global options and included files first. Avoid duplicate settings. Keep current TLS, listener, authentication and ACL settings. Use the existing Mosquitto state directory on a persistent Azure disk, writable by the broker and protected like the history database. Queued messages can contain locations.

```conf
persistence true
persistence_location /var/lib/mosquitto/
autosave_on_changes false
autosave_interval 60
max_inflight_messages 20
max_queued_messages 10000
max_queued_bytes 16777216
queue_qos0_messages false
```

An uninterrupted broker can keep the session in memory while SlopeWatch is down. Built-in persistence also saves sessions and queued messages on clean broker shutdown and periodically. A broker or VM crash can lose changes since the last successful save. Review disk space, save latency, and any configured `persistent_client_expiration` against the longest outage. Publisher PUBACK confirms the broker accepted the publication. It cannot confirm a SQLite commit.

Size the per-client queue using the combined peak QoS 1 rate across nodes times the outage in seconds, with headroom for bursts and recovery. At five messages per second, ten minutes needs 3,000 messages. The example allows 10,000 queued messages or 16 MiB, whichever is reached first, in addition to in-flight deliveries. Mosquitto can silently drop further messages. Account for other clients and broker memory overhead. Monitor broker queue drops and ensure sustained drain throughput exceeds ingress. Avoid unlimited queues.

The application rejects payloads over 32 KiB after Paho receives them. Bound packet size at the broker too. For a dedicated broker, consider `max_packet_size 65536` after checking the needs of all clients, including MQTT headers and topics. These global settings affect other users of a shared broker. See the [Mosquitto configuration reference](https://mosquitto.org/man/mosquitto-conf-5.html) and [MQTT session behavior](https://mosquitto.org/man/mqtt-7.html).

## What survives

* The subscriber registers an ordered handler before connecting with MQTT 3.1.1 Clean Session disabled. It refreshes all four subscriptions even after resumption in case an earlier process died before SUBACK. Retained controls can arrive again.
* A single writer commits valid observations and their identities in the same SQLite transaction. It sends PUBACK in arrival order after commit. A crash before commit leaves the observation available for redelivery. A crash between commit and PUBACK results in a duplicate check. Deduplication lasts for the identity retention window. Confirmed duplicates, quarantined conflicts and expired readings all complete their transaction before acknowledgement. Retained status and metadata replace the corresponding node fields.
* Permanently invalid packets, including unsupported schemas, bad topics and oversized payloads, are counted and acknowledged in order. A storage error instead holds the same batch for retry with delays from 100 ms to five seconds. Investigate persistent `write_retrying`, rising `write_failures`, disk space and service logs. A failed shutdown write remains unacknowledged.
* A bounded queue of 512 deliveries feeds batches of up to 64 observations or acknowledgements. On QoS 1 overflow, the subscriber stops admission and allows up to two seconds for earlier acknowledgements before disconnecting. It backs off until storage recovers and the queue is at most half full. The broker can then redeliver outstanding packets. `mqtt_backpressure` counts these saturation events. Process counters reset on restart. QoS 0 can be lost during downtime or overload.
* Backfill preserves capture time and records collector receipt separately. The [C.3.2.1 warning rules](warnings.md) still exclude delayed evidence, reset pending time after restart and publish state changes only after persistence. MQTT DUP and session resumption cannot classify individual readings as historical. A very short first delivery within the normal timing tolerances remains indistinguishable from live traffic.

## Reproduce locally

From `server/`, put Mosquitto on PATH or set `SW_TEST_MOSQUITTO` to its executable. The tests launch temporary brokers on loopback and never use deployment credentials or `SW_BROKER`. A missing executable skips these integration tests unless an explicit path was supplied.

```sh
SW_TEST_MOSQUITTO=/usr/sbin/mosquitto go test -count=1 -v -run '^TestMosquitto(Restart|Crash|Backpressure)$' .
```

The restart test queues severe historical motion behind malformed JSON with a one-packet window. It checks the stored timestamps, duplicate handling and absence of live warning transitions. The overload test stalls SQLite and fills a two-slot queue. The crash tests exit a subscriber subprocess during an open transaction and immediately after commit, then reopen the same database and resume the same client ID. The broker stays running throughout each test. These tests cover subscriber failure, independently of broker disk recovery.
