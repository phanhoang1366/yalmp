import type { Station } from "./main";
import { local } from "./time";
import { deliveryRows, type Delivery } from "./delivery";
export function duration(seconds: number) {
  let s = Math.floor(seconds);
  const bits = [];
  for (const [size, unit] of [
    [86400, "d"],
    [3600, "h"],
    [60, "min"],
    [1, "s"],
  ] as const) {
    if (s >= size) {
      bits.push(Math.floor(s / size) + " " + unit);
      s %= size;
    }
    if (bits.length === 2) break;
  }
  return bits.join(" ") || "0 s";
}
type Rows = Array<[string, unknown, string?]>;
function format(v: unknown, unit = "") {
  if (v == null) return "Unknown";
  if (typeof v === "boolean")
    return unit === "enabled" ? (v ? "Enabled" : "Disabled") : v ? "Yes" : "No";
  if (typeof v === "number") {
    if (unit === "s") return v < 1 ? Math.round(v * 1000) + " ms" : duration(v);
    if (unit === "ms") return Math.round(v) + " ms";
    return (
      (unit === "Hz"
        ? v.toFixed(2)
        : v.toLocaleString(undefined, { maximumFractionDigits: 2 })) +
      (unit ? " " + unit : "")
    );
  }
  return String(v);
}
export function diagnostics(root: HTMLElement, n: Station, timing?: Delivery) {
  const prev = root.dataset.node === n.node;
  const open = new Set(
    [...root.querySelectorAll("details[open]")].map((d) => d.id),
  );
  const focus = document.activeElement?.closest("details")?.id;
  root.dataset.node = n.node;
  const heading = document.createElement("h2");
  heading.textContent = "Diagnostics";
  root.replaceChildren(heading);
  function section(name: string, rows: Rows, note = "", raw = false) {
    const known = rows.filter(([, v]) => v !== undefined);
    if (!known.length) return;
    const group = document.createElement("details"),
      summary = document.createElement("summary");
    summary.textContent = name;
    group.id = "diag-" + name.replaceAll(" ", "-");
    group.open = prev ? open.has(group.id) : name === "Device";
    group.append(summary);
    if (note) {
      const intro = document.createElement("small");
      intro.textContent = note;
      group.append(intro);
    }
    if (raw) {
      const pre = document.createElement("pre");
      pre.textContent = JSON.stringify(
        Object.fromEntries(known.map(([k, v]) => [k, v])),
        null,
        2,
      );
      group.append(pre);
    } else {
      const list = document.createElement("dl");
      for (const [k, v, u] of known) {
        const dt = document.createElement("dt"),
          dd = document.createElement("dd");
        dt.textContent = k;
        dd.textContent = format(v, u);
        list.append(dt, dd);
      }
      group.append(list);
    }
    root.append(group);
    if (group.id === focus) summary.focus({ preventScroll: true });
  }
  const { HEALTH: health, HB: hb } = n.latest;
  const latest =
    hb &&
    (!health ||
      (hb.at > health.at && (hb.gateway || hb.session !== health.session)))
      ? hb
      : health;
  const h = latest?.data ?? {};
  const gateway = h.health as Record<string, unknown> | undefined;
  const previous =
    health && latest === hb && health.session === hb.session
      ? (health.data.health as Record<string, unknown> | undefined)
      : undefined;
  const stats = h.statistics as Record<string, unknown> | undefined;
  const delivery = h.delivery as Record<string, unknown> | undefined;
  const storage = h.storage as Record<string, unknown> | undefined;
  const mostRecent = Object.values(n.latest)
    .filter((r) => r.mode)
    .sort((a, b) => b.at - a.at)[0];
  const calibration: Rows = [];
  for (const [key, result] of Object.entries(n.latest.ENV?.derived ?? {})) {
    const name = key === "rain_state" ? "Rain plate" : "Relative soil moisture";
    const p = result.profile;
    calibration.push(
      [name, "v" + p.version + (p.provisional ? " · Provisional" : "")],
      ["Method", p.method + " · " + p.reference.replaceAll("_", " ")],
      ["Dry / wet ADC", p.dry_adc + " / " + p.wet_adc],
      ["Effective from", local(Date.parse(p.effective_at))],
    );
  }
  section(
    "Calibration",
    calibration,
    "Percentages describe relative sensor response. Plate state describes surface wetness.",
  );
  section("Device", [
    [
      "Source",
      new Map([
        ["ios", "iOS"],
        ["gateway", "Gateway"],
        ["android", "Android"],
        ["esp32", "ESP32"],
      ]).get(n.source) ??
        (n.source || "Unknown"),
    ],
    ["Site", n.site || undefined],
    ["Deployment", mostRecent?.mode || n.meta?.deployment_mode],
    ["Battery", h.battery_pct, "%"],
    ["Serial connected", gateway?.serial_connected],
    ["Heartbeat missing", gateway?.heartbeat_missing],
    ["Free heap", hb?.data.free_heap_bytes, "bytes"],
    ["UART transmit error", hb?.data.uart_tx_error],
    ["CRC errors", stats?.crc_errors],
    ["Frames received", stats?.frames_received],
  ]);
  if (timing)
    section(
      "Telemetry delivery",
      deliveryRows(timing, n.node),
      "Apparent delay includes buffering and clock differences. A timely packet still needs valid, sufficiently frequent measurements for live assessment.",
    );
  section(
    "Motion acquisition",
    [
      ["Effective sample rate", h.effective_sample_rate_hz, "Hz"],
      ["Gyroscope rate", h.gyro_rate_hz, "Hz"],
      ["Valid windows", h.motion_valid_windows],
      ["Invalid windows", h.motion_invalid_windows],
      ["Estimated missed samples", h.estimated_missed_motion_samples],
      ["Maximum sample gap", h.max_sample_gap_ms, "ms"],
      ["Maximum processing gap", h.max_processing_gap_ms, "ms"],
      ["Last motion age", h.last_motion_age_ms, "ms"],
      ["Motion stale", gateway?.motion_stale ?? h.motion_stale],
    ],
    h.motion_valid_windows !== undefined
      ? "Windows and missed samples cover this acquisition session. Rates reflect recent samples."
      : "",
  );
  section(
    "Background monitoring",
    [
      ["Application state", h.application_state],
      ["Background monitoring", h.background_monitoring_enabled, "enabled"],
      ["Last completed absence", h.foreground_absence_s, "s"],
    ],
    h.foreground_absence_s !== undefined
      ? "The last background interval can predate this acquisition session."
      : "",
  );
  section("Location", [
    [
      "Receiver connected",
      gateway?.receiver_connected ??
        h.receiver_connected ??
        previous?.receiver_connected,
    ],
    [
      "Fix available",
      gateway?.fix_available ?? h.fix_available ?? previous?.fix_available,
    ],
    ["Fix time source", n.latest.POS?.data.fix_time_source],
    ["Fix age at acceptance", n.latest.POS?.data.fix_age_s, "s"],
    ["Background location", h.background_location_enabled, "enabled"],
    ["Updates paused", h.location_updates_paused],
    ["Last fix age", h.last_location_age_s, "s"],
  ]);
  const signal = n.latest.ENV?.soil;
  if (signal)
    section(
      "Soil signal",
      [
        ["Quality", signal.quality],
        ["Raw ADC range", rangeLabel(signal.raw_range) || undefined],
        [
          "Filtered ADC range",
          signal.range
            ? rangeLabel(signal.range.status) +
              (signal.range.clamped ? " · Relative value limited" : "")
            : undefined,
        ],
        ["Median window", signal.samples + " of " + signal.required],
        ["Window span", signal.span_ms / 1000, "s"],
        ["Recent reversals", signal.disturbances],
        ["Observation period", signal.period_ms / 1000, "s"],
        ["Minimum swing", signal.swing_counts, "counts"],
      ],
      "Three sharp reversals flag noise. Only good signals can contribute to soil assessment. Stability alone cannot establish accuracy.",
    );
  section("Environment", [
    ["Last pressure age", h.last_pressure_age_s, "s"],
    ["Environment stale", gateway?.environment_stale ?? h.environment_stale],
  ]);
  section(
    "MQTT transport",
    [
      ["Connected", gateway?.mqtt_connected],
      ["Submitted", h.mqtt_submitted],
      ["Acknowledged", h.mqtt_acknowledged ?? delivery?.acknowledged],
      ["Sent at QoS 0", h.mqtt_sent_qos0],
      ["Pending", h.mqtt_pending ?? stats?.mqtt_pending],
      ["Dropped", h.mqtt_dropped ?? stats?.mqtt_dropped],
      ["Expired", h.mqtt_expired],
      ["Capacity drops", h.mqtt_capacity_drops],
      ["Reconnects", h.mqtt_reconnects ?? delivery?.reconnects],
      ["Outbox records", storage?.pending_count],
      ["Oldest pending age", storage?.oldest_pending_age_s, "s"],
    ],
    h.mqtt_pending !== undefined ? "Pending is a snapshot." : "",
  );
  section("Session information", [
    ["Acquisition session", latest?.session],
    ["Gateway session", latest?.gateway || undefined],
    ["Diagnostic sequence", latest?.seq || undefined],
    [
      "Source uptime",
      latest?.tick == null ? undefined : latest.tick / 1000,
      "s",
    ],
    ["Diagnostics measured", latest && local(latest.at)],
    ["Diagnostics received", latest && local(latest.seen)],
  ]);
  section(
    "Raw diagnostics",
    [
      ["HEALTH", health],
      ["HB", hb],
      ["Metadata", n.meta],
    ],
    "",
    true,
  );
}
import { rangeLabel } from "./ui";
