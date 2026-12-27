import {
  get,
  escapeText,
  table,
  paint,
  rangeLabel,
  type SoilRange,
} from "./ui";
import { deliveryTable, type Delivery } from "./delivery";
import { WarningDashboard } from "./warnings";
import { updateNotifications } from "./notifications";
import { updateExperiments } from "./experiments";
import { HistoryChart } from "./chart";
import { renderSites, type Sites } from "./assessment";
import { maintenanceLabel, management, type Maintenance } from "./maintenance";
let sites: Sites | undefined;
import { local, siteClock } from "./time";
import { Geography, type Provider } from "./geography";
import { diagnostics, duration } from "./diagnostics";
export type Reading = {
  soil?: {
    raw_range?: string;
    range?: SoilRange;
    filtered: number | null;
    quality: "good" | "insufficient" | "noisy" | "stale" | "invalid";
    samples: number;
    required: number;
    span_ms: number;
    period_ms: number;
    disturbances: number;
    swing_counts: number;
  };
  derived?: Record<
    string,
    {
      value: number | string | null;
      out_of_range: boolean;
      profile: {
        version: number;
        reference: string;
        effective_at: string;
        method: string;
        provisional: boolean;
        dry_adc: number;
        wet_adc: number;
      };
    }
  >;
  ttl_ms: number;
  seen: number;
  mode: string;
  gateway: string;
  seq: string;
  tick: number;
  field_stale?: Record<string, boolean>;
  fields?: Record<
    string,
    { at: number; value: number | null; age_ms?: number }
  >;
  basis: string;
  at: number;
  stale: boolean;
  session: string;
  data: Record<string, unknown>;
};
export type Station = {
  maintenance?: Maintenance | null;
  installation?: [number, number];
  node: string;
  site: string;
  state: string;
  source: string;
  last_seen: number | null;
  last_valid: Record<string, number>;
  meta?: { capabilities?: Record<string, boolean>; deployment_mode?: string };
  latest: Record<string, Reading>;
};
type Stats = Record<string, number> & {
  delivery?: Delivery;
  mqtt: boolean;
  maps: Provider;
  sites_configured: boolean;
  can_manage_maintenance: boolean;
};
type MotionEvent = {
  node: string;
  at: number;
  impacts: number;
  vibrations: number;
  peak_g: number;
};
const fields: Record<string, [string, string, string, string, number]> = {
  peak_g: ["MOT", "accelerometer", "Peak", "g", 3],
  rms_g: ["MOT", "accelerometer", "RMS", "g", 3],
  roll_deg: ["MOT", "accelerometer", "Roll", "°", 2],
  pitch_deg: ["MOT", "accelerometer", "Pitch", "°", 2],
  temperature_c: ["ENV", "air_temperature", "Temperature", "°C", 2],
  humidity_percent: ["ENV", "relative_humidity", "Humidity", "%", 1],
  soil_relative_percent: [
    "ENV",
    "soil_moisture",
    "Relative soil moisture",
    "%",
    1,
  ],
  rain_state: ["ENV", "surface_wetness", "Rain plate", "Dry/Wet", 0],
  rain_raw: ["ENV", "surface_wetness", "Rain plate ADC", "counts", 0],
  soil_raw: ["ENV", "soil_moisture", "Soil ADC — raw", "counts", 0],
  soil_filtered: ["ENV", "soil_moisture", "Soil ADC — filtered", "counts", 0],
  pressure_hpa: ["ENV", "pressure", "Pressure", "hPa", 2],
  light_lux: ["ENV", "ambient_light", "Ambient light", "lx", 1],
  latitude_deg: ["POS", "location", "Latitude", "°", 5],
  longitude_deg: ["POS", "location", "Longitude", "°", 5],
  altitude_m: ["POS", "location", "Altitude", "m", 1],
  horizontal_accuracy_m: ["POS", "location", "Accuracy", "m", 1],
  hdop: ["POS", "location", "HDOP", "", 2],
  satellites: ["POS", "location", "Satellites", "", 0],
  fix_quality: ["POS", "location", "Fix quality", "", 0],
  battery_pct: ["HEALTH", "battery", "Battery", "%", 0],
};
const el = (id: string) => document.getElementById(id)!;
const select = (id: string) => el(id) as HTMLSelectElement;
const station = select("station");
const overviewChart = new HistoryChart(el("overviewChart"), true);
const detailChart = new HistoryChart(el("history"), false);
const geography = new Geography();
const warnings = new WarningDashboard();
detailChart.onRange = () => geography.range(detailChart.seconds);
const warn = (s: string) => '<span class="warn">' + escapeText(s) + "</span>";
const when = (at: number | null) => (at ? local(at) : "Never");
const systemClock = siteClock();
let receivedAt = performance.now();
const absolute = new Set<number>();
function age(at: number | null) {
  if (!at || !stats) return "Never";
  const elapsed = stats.now + performance.now() - receivedAt - at;
  const stamp = local(at);
  const relative =
    elapsed < 0 ? "Clock ahead" : duration(elapsed / 1000) + " ago";
  return `<button type="button" class="age" data-time="${at}" title="${stamp}" aria-label="${relative}, ${stamp}">${absolute.has(at) ? stamp : relative}</button>`;
}
document.addEventListener("click", (e) => {
  const target = (e.target as Element).closest<HTMLButtonElement>("button.age");
  if (!target) return;
  const at = Number(target.dataset.time);
  if (absolute.has(at)) absolute.delete(at);
  else {
    absolute.clear();
    absolute.add(at);
  }
  target.textContent = absolute.has(at)
    ? when(at)
    : duration(
        Math.max(0, stats!.now + performance.now() - receivedAt - at) / 1000,
      ) + " ago";
});
const label = (s: string) =>
  s.charAt(0).toUpperCase() + s.slice(1).replaceAll("_", " ");
function pairs(items: Record<string, unknown>, prefix = ""): string {
  return Object.entries(items)
    .map(([k, v]) =>
      v && typeof v === "object"
        ? pairs(v as Record<string, unknown>, prefix + label(k) + " · ")
        : "<dt>" +
          escapeText(prefix + label(k)) +
          "</dt><dd>" +
          escapeText(v ?? "Unknown") +
          "</dd>",
    )
    .join("");
}
function options(
  s: HTMLSelectElement,
  values: string[],
  name = (v: string) => v,
) {
  const old = s.value;
  if (
    Array.from(s.options)
      .map((o) => o.value)
      .join("|") === values.join("|")
  )
    return;
  s.replaceChildren(...values.map((v) => new Option(name(v), v)));
  if (values.includes(old)) s.value = old;
}
let nodes: Station[] = [],
  events: MotionEvent[] = [],
  stats: Stats | undefined,
  failed = false;
const rawKey = (key: string) =>
  key === "rain_state"
    ? "rain_raw"
    : key === "soil_relative_percent" || key === "soil_filtered"
      ? "soil_raw"
      : key;
const available = (n: Station) =>
  Object.keys(fields).filter((k) => {
    const [kind, cap] = fields[k];
    if (k === "soil_filtered")
      return (
        n.meta?.capabilities?.[cap] ??
        (!!n.latest.ENV?.soil || "soil_raw" in n.last_valid)
      );
    if (rawKey(k) !== k)
      return (
        !!n.latest.ENV?.derived?.[k] && n.meta?.capabilities?.[cap] !== false
      );
    const r = n.latest[kind];
    if (kind === "POS" && !["latitude_deg", "longitude_deg"].includes(k))
      return (
        n.meta?.capabilities?.[cap] !== false &&
        (typeof r?.data[k] === "number" || k in n.last_valid)
      );
    return (
      n.meta?.capabilities?.[cap] ??
      (k in (r?.data ?? {}) || k in (r?.fields ?? {}) || k in n.last_valid)
    );
  });
function readingValue(r: Reading | undefined, k: string) {
  if (k === "soil_filtered" || k === "soil_relative_percent")
    return r?.soil?.filtered;
  const key = rawKey(k);
  return r?.fields?.[key] ? r.fields[key].value : r?.data[key];
}
function value(n: Station, k: string) {
  const [kind, , , unit, precision] = fields[k],
    r = n.latest[kind],
    v = readingValue(r, k);
  const signal = r?.soil;
  if (
    (k === "soil_filtered" || k === "soil_relative_percent") &&
    signal &&
    signal.filtered == null
  ) {
    if (signal.quality === "insufficient")
      return (
        warn("Insufficient") + " · " + signal.samples + "/" + signal.required
      );
    return warn(signal.quality === "invalid" ? "Invalid" : "Stale");
  }
  const result = r?.derived?.[k];
  if (result && typeof v === "number") {
    const value = result.value;
    const display =
      typeof value === "number"
        ? value.toFixed(precision) + " " + unit
        : value === null || failed
          ? "Unknown"
          : escapeText(value);
    return (
      display +
      (result.out_of_range
        ? " " +
          warn(
            (k === "soil_relative_percent" &&
              rangeLabel(signal?.range?.status)) ||
              "Outside reference range",
          )
        : "")
    );
  }
  if (typeof v === "number") return v.toFixed(precision) + " " + unit;
  if (v === null && kind !== "HEALTH" && kind !== "POS")
    return (
      warn("Invalid") +
      (n.last_valid[rawKey(k)]
        ? "<small>Last valid " + age(n.last_valid[rawKey(k)]) + "</small>"
        : "")
    );
  if (kind === "ENV" && n.last_valid[rawKey(k)])
    return (
      warn("Stale") +
      "<small>Last valid " +
      age(n.last_valid[rawKey(k)]) +
      "</small>"
    );
  return "No reading";
}
function state(n: Station, kind: string, key?: string) {
  const r = n.latest[kind];
  if (!r) return "";
  const stale = r.stale || (key && r.field_stale?.[rawKey(key)]);
  const field = key ? r.fields?.[rawKey(key)] : undefined;
  return (
    (failed ? warn("Update failed") : stale ? warn("Stale") : "Current") +
    " · " +
    age(field ? field.at - (field.age_ms ?? 0) : r.at)
  );
}
function summary(n: Station, kind: string) {
  const all = available(n);
  const keys = all
    .filter(
      (k) =>
        !(
          (k === "rain_raw" && all.includes("rain_state")) ||
          (k === "soil_raw" && all.includes("soil_filtered")) ||
          (k === "soil_filtered" && all.includes("soil_relative_percent"))
        ),
    )
    .filter(
      (k) => fields[k][0] === kind && (kind !== "MOT" || k.endsWith("_g")),
    );
  if (!keys.length) {
    const caps = n.meta?.capabilities;
    return Object.values(fields)
      .filter((f) => f[0] === kind)
      .every((f) => caps?.[f[1]] === false)
      ? "Unsupported"
      : "Unknown";
  }
  const r = n.latest[kind];
  const lines = keys.map(
    (k) =>
      fields[k][2] +
      " " +
      value(n, k) +
      (rawKey(k) === "soil_raw" && r?.soil?.quality === "noisy"
        ? " " + warn("Noisy")
        : "") +
      (rawKey(k) === "soil_raw" &&
      r?.soil?.quality === "insufficient" &&
      r.soil.filtered != null
        ? " " + warn("Sparse")
        : "") +
      (r?.field_stale?.[rawKey(k)] &&
      !r.stale &&
      typeof readingValue(r, k) === "number"
        ? " " + warn("Stale")
        : ""),
  );
  if (!r) return lines.join("<br>");
  const current = keys.some(
    (k) =>
      typeof readingValue(r, k) === "number" && !r.field_stale?.[rawKey(k)],
  );
  return (
    lines.join("<br>") +
    "<small>" +
    (current || r.stale ? state(n, kind) : age(r.at)) +
    "</small>"
  );
}
function faults(n: Station) {
  const m = n.latest.MOT?.data,
    h = n.latest.HEALTH?.data ?? {},
    g = (
      (n.latest.HB?.at ?? 0) > (n.latest.HEALTH?.at ?? 0)
        ? (n.latest.HB.data.health ?? n.latest.HB.data)
        : (h.health ?? h)
    ) as Record<string, unknown>;
  return [
    m?.i2c_fault && "I²C fault",
    m?.overrun && "Overrun",
    m?.valid === true &&
      m?.vibration_active &&
      (n.latest.MOT.stale ? "Vibration at last reading" : "Vibration active"),
    g.serial_connected === false && "Serial disconnected",
    g.heartbeat_missing && "Heartbeat missing",
    !n.latest.MOT &&
      n.meta?.capabilities?.accelerometer &&
      g.motion_stale &&
      "Motion stale",
    !n.latest.ENV &&
      available(n).some((k) => fields[k][0] === "ENV") &&
      g.environment_stale &&
      "Environment stale",
  ]
    .filter(Boolean)
    .map((v) => warn(String(v)))
    .join("<br>");
}
function reporting(n: Station) {
  return n.state === "Reporting"
    ? failed || !stats?.mqtt
      ? warn("Unverified")
      : '<span class="ok">Reporting</span>'
    : warn(n.state);
}
function eventName(e: MotionEvent) {
  return [
    e.impacts === 1 ? "Impact" : e.impacts ? e.impacts + " impacts" : "",
    e.vibrations === 1
      ? "Vibration started"
      : e.vibrations
        ? e.vibrations + " vibration starts"
        : "",
  ]
    .filter(Boolean)
    .join(" · ");
}
function render() {
  const page = location.hash.split("/")[0].slice(1);
  const view = ["system", "node", "site", "experiments"].includes(page)
    ? page
    : "overview";
  for (const link of document.querySelectorAll<HTMLAnchorElement>("nav a")) {
    const id = link.hash.slice(1);
    el(id).hidden = id !== view;
    if (id === view) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  }
  const warning = el("warning");
  warning.textContent = failed
    ? stats
      ? "Server unavailable. Showing stale readings."
      : "Server unavailable. Retrying…"
    : stats && !stats.mqtt
      ? "Broker unavailable. Showing stored readings."
      : "";
  warning.hidden = !warning.textContent;
  updateExperiments(view, sites, nodes, failed);
  warnings.update(view, sites, nodes, failed);
  if (!stats) return;
  geography.update(view, nodes, stats.maps, stats.now, failed || !stats.mqtt);
  const focused = document.activeElement as HTMLElement;
  const timeFocus = focused.dataset?.time;
  const restoreAge = () => {
    if (timeFocus)
      document
        .querySelector<HTMLElement>(
          'section:not([hidden]) [data-time="' + timeFocus + '"]',
        )
        ?.focus({ preventScroll: true });
  };
  if (view === "system") {
    void updateNotifications();
    paint(el("delivery"), deliveryTable(stats.delivery));
    el("stats").innerHTML =
      "<dl>" +
      pairs({
        MQTT: stats.mqtt ? "Connected" : "Disconnected",
        "Uptime (s)": stats.uptime_s,
        "Messages/s since start": stats.messages_per_second.toFixed(2),
        Received: stats.received,
        Stored: stats.stored,
        "Persistent session resumed": stats.mqtt_session_present,
        "MQTT backpressure events": stats.mqtt_backpressure,
        "Retrying a failed write": stats.write_retrying,
        Duplicates: stats.duplicates,
        "Identity conflicts": stats.conflicts,
        Malformed: stats.malformed,
        "Missing source": stats.missing_source,
        "Invalid or conflicting source in packet": stats.invalid_source,
        Unsupported: stats.unsupported,
        "Topic mismatches": stats.topic_errors,
        Expired: stats.expired,
        Queue: stats.queue + " / " + stats.capacity,
        Rejected: stats.rejected,
        "Connection errors": stats.connection_errors,
        "Database including WAL":
          (stats.database_bytes / 1048576).toFixed(2) + " MiB",
        "Write failures": stats.write_failures,
      }) +
      "</dl>";
  } else if (view === "overview") {
    const focus = Array.from(el("overview").querySelectorAll("a")).indexOf(
      document.activeElement as HTMLAnchorElement,
    );
    el("nodes").innerHTML = table(
      ["Node", "Last received", "Motion", "Environment", "Status"],
      nodes.map((n) => [
        '<a href="#node/' +
          n.node +
          '">' +
          n.node +
          "</a><small>" +
          escapeText(n.site) +
          "</small>",
        age(n.last_seen),
        summary(n, "MOT"),
        summary(n, "ENV"),
        (n.maintenance
          ? escapeText(maintenanceLabel(n.maintenance)) +
            "<small>" +
            escapeText(n.state) +
            "</small>"
          : reporting(n)) +
          "<small>" +
          faults(n) +
          "</small>",
      ]),
      "No nodes have reported.",
    );
    el("events").innerHTML = table(
      ["Node", "Time", "Event", "Peak"],
      events.map((e) => [
        '<a href="#node/' + e.node + '">' + e.node + "</a>",
        age(e.at),
        eventName(e),
        e.peak_g.toFixed(3) + " g",
      ]),
      "No recorded events.",
    );

    overviewChart.update(
      nodes.filter((n) => available(n).includes("peak_g")),
      sites?.sites.length ? [inclination] : [],
      stats.now,
      failed,
    );
    restoreAge();
    if (focus >= 0)
      el("overview")
        .querySelectorAll("a")
        [focus]?.focus({ preventScroll: true });
  } else if (view === "node") {
    options(
      station,
      nodes.map((n) => n.node),
    );
    const target = location.hash.split("/")[1];
    if (nodes.some((n) => n.node === target)) station.value = target;
    const n = nodes.find((n) => n.node === station.value);
    management(n, stats.can_manage_maintenance, failed, poll);
    geography.details(n);
    renderSites(el("assessment"), n ? sites : undefined, n?.node);
    const keys = n ? available(n) : [];
    const historyFields: [string, string, string, number][] = [];
    for (const k of keys) {
      const [, , title, unit, precision] = fields[k];
      historyFields.push([
        k,
        title + (unit ? " (" + unit + ")" : ""),
        unit,
        precision,
      ]);
      if (k === "soil_filtered")
        historyFields.push([
          "soil_compare",
          "Soil ADC — raw + filtered (counts)",
          "counts",
          0,
        ]);
    }
    if (n && sites?.assessments[n.node] && keys.includes("peak_g"))
      historyFields.push(inclination);
    detailChart.update(n ? [n] : [], historyFields, stats.now, failed);
    if (!n) {
      el("current").textContent = "No nodes have reported.";
      el("diagnostics").replaceChildren();
      return;
    }
    const disabled = Object.entries(n.meta?.capabilities ?? {})
      .filter(([, v]) => !v)
      .map(([k]) => escapeText(label(k)));
    el("current").innerHTML =
      "<p>" +
      reporting(n) +
      " · Last received " +
      age(n.last_seen) +
      "</p>" +
      faults(n) +
      table(
        ["Measurement", "Reading", "Freshness"],
        keys.map((k) => {
          const [kind, , title] = fields[k],
            r = n.latest[kind],
            at = kind === "ENV" ? r?.fields?.[rawKey(k)]?.at : r?.at;
          return [
            title,
            value(n, k) +
              (k === "soil_filtered" && r?.soil
                ? "<small>Signal quality · " +
                  label(r.soil.quality) +
                  (r.soil.range
                    ? " · " + rangeLabel(r.soil.range.status)
                    : "") +
                  "</small>"
                : ""),
            typeof readingValue(r, k) === "number"
              ? state(n, kind, k)
              : at
                ? age(at)
                : "Unknown",
          ];
        }),
        "Sensor availability unknown.",
      ) +
      (disabled.length
        ? "<p>Unsupported or unavailable · " + disabled.join(", ") + "</p>"
        : "");
    diagnostics(el("diagnostics"), n, stats.delivery);
    restoreAge();
  }
}
const inclination: [string, string, string, number] = [
  "inclination_deg",
  "Relative inclination (°)",
  "°",
  2,
];
let timer = 0,
  polling = false,
  refreshPending = false;
async function poll() {
  if (polling) {
    refreshPending = true;
    return;
  }
  refreshPending = false;
  clearTimeout(timer);
  polling = true;
  try {
    const s = await get<Stats>("system");
    const checked = performance.now();
    const list = await get<Station[]>("nodes");
    while (list.length % 100 === 0 && list.length && list.length < 1000) {
      const next = await get<Station[]>(
        "nodes?after=" + list[list.length - 1].node,
      );
      if (!next.length) break;
      list.push(...next);
    }
    events = await get<MotionEvent[]>("events");
    sites = s.sites_configured
      ? await get<Sites>(
          location.hash.split("/")[0] === "#site" ? "sites?cached=1" : "sites",
        ).catch(() => undefined)
      : { sites: [], assessments: {}, summaries: {}, at: s.now };
    nodes = list;
    stats = s;
    receivedAt = checked;
    failed = false;
    el("sync").textContent = "System check " + systemClock.time(s.now);
    el("sync").title = "System status as of " + local(s.now);
  } catch {
    failed = true;
    el("sync").textContent = "System check failed";
    el("sync").removeAttribute("title");
  } finally {
    polling = false;
    timer = window.setTimeout(
      poll,
      refreshPending ? 0 : document.hidden ? 30000 : 3000,
    );
  }
  render();
}
station.onchange = () => (location.hash = "node/" + station.value);
window.onhashchange = render;
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) void poll();
});
render();
void poll();
