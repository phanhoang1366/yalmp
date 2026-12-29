import {
  get,
  fixed,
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
import { NodeInventory, displayName, connectivity } from "./inventory";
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
  meta?: {
    display_name?: string;
    name?: string;
    capabilities?: Record<string, boolean>;
    deployment_mode?: string;
  };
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
const inventory = new NodeInventory(nodeCells, (matches, active) => {
  if (stats)
    geography.update(
      "overview",
      matches,
      stats.maps,
      stats.now,
      failed || !stats.mqtt,
      active && nodes.length > 0,
    );
});
const warnings = new WarningDashboard();
detailChart.onRange = () => geography.range(detailChart.seconds);
const warn = (s: string) => '<span class="warn">' + escapeText(s) + "</span>";
const when = (at: number | null) => (at ? local(at) : "Never");
const systemClock = siteClock();
let receivedAt = performance.now();
const absolute = new Set<number>();
function sinceTime(at: number, compact: boolean) {
  const elapsed = stats!.now + performance.now() - receivedAt - at;
  if (elapsed < 0) return "Clock ahead";
  const since = duration(elapsed / 1000);
  return (compact ? since.replace(/ (min|[dhms])/g, "$1") : since) + " ago";
}
function age(at: number | null, compact = false) {
  if (!at || !stats) return "Never";
  const stamp = local(at);
  const relative = sinceTime(at, compact);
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
    : sinceTime(at, !!target.closest("#nodes"));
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
// Use the same field eligibility and source clocks as Node details.
function summary(n: Station, kind: "ENV" | "MOT", all: string[]) {
  const keys = all.filter((k) => fields[k][0] === kind && rawKey(k) === k);
  if (!keys.length) {
    const unsupported = Object.values(fields)
      .filter((f) => f[0] === kind)
      .every((f) => n.meta?.capabilities?.[f[1]] === false);
    return `<span class="emptySignal"><span>${kind === "MOT" ? "Motion" : "Environment"}</span>${unsupported ? "Unsupported" : "Unknown"}</span>`;
  }
  const r = n.latest[kind];
  const freshness = (at: number, stale: boolean) =>
    `<small class="readingAge">${failed ? warn("Update failed") : stale ? warn("Stale") : "Current"} · ${age(at, true)}</small>`;
  const measure = (name: string, text: string, always = false) =>
    `<span class="reading"><span class="${always ? "" : "mobileLabel"}">${name}</span> <span>${text}</span></span>`;
  if (kind === "MOT") {
    const peak = readingValue(r, "peak_g"),
      rms = readingValue(r, "rms_g");
    const text = !r
      ? "No reading"
      : r.data.valid === false ||
          typeof peak !== "number" ||
          typeof rms !== "number"
        ? warn("Invalid")
        : fixed(peak, 3) + " / " + fixed(rms, 3) + " g";
    return (
      measure("Peak / RMS", text, true) + (r ? freshness(r.at, r.stale) : "")
    );
  }
  // Fields may be carried from different ENV packets or have different acquisition ages.
  const groups = new Map<
    string,
    { at: number; stale: boolean; lines: string[][] }
  >();
  const provisional: string[] = [],
    limits: string[] = [];
  const names: Record<string, string> = {
    temperature_c: "Temperature",
    humidity_percent: "Humidity",
    soil_raw: "Soil",
    rain_raw: "Rain",
    pressure_hpa: "Pressure",
    light_lux: "Light",
  };
  for (const k of keys) {
    const field = r?.fields?.[k],
      raw = readingValue(r, k);
    const at = field
      ? field.at - (field.age_ms ?? 0)
      : raw === undefined
        ? 0
        : (r?.at ?? 0);
    const stale = !!(r?.stale || r?.field_stale?.[k]);
    const key = at + "/" + stale;
    let group = groups.get(key);
    if (!group) {
      group = { at, stale, lines: [[], [], []] };
      groups.set(key, group);
    }
    const soil = k === "soil_raw",
      rain = k === "rain_raw",
      name = names[k];
    const derived = soil
      ? r?.derived?.soil_relative_percent
      : rain
        ? r?.derived?.rain_state
        : undefined;
    const signal = r?.soil;
    let text: string;
    if (typeof raw !== "number")
      text =
        raw !== undefined
          ? warn("Invalid")
          : n.last_valid[k]
            ? warn("Stale") + " · Last valid " + age(n.last_valid[k], true)
            : "No reading";
    else if (soil || rain) {
      if (!derived) text = raw + " ADC";
      else {
        if (derived.profile.provisional) provisional.push(name.toLowerCase());
        if (soil) {
          text =
            typeof derived.value === "number"
              ? fixed(derived.value, 1).replace(/\.0$/, "") + "%"
              : signal?.quality === "insufficient"
                ? `Warming up ${signal.samples}/${signal.required}`
                : signal?.quality === "invalid"
                  ? warn("Invalid")
                  : signal?.quality === "stale"
                    ? warn("Stale")
                    : "Unknown";
          if (derived.out_of_range || signal?.range?.clamped)
            limits.push(
              "Soil · " +
                (rangeLabel(signal?.range?.status) ||
                  "Outside reference range"),
            );
          if (
            signal?.raw_range?.startsWith("beyond_") &&
            signal.raw_range !== signal.range?.status
          )
            limits.push("Raw soil · " + rangeLabel(signal.raw_range));
        } else {
          text = failed ? "Unknown" : escapeText(derived.value ?? "Unknown");
          if (derived.out_of_range) limits.push("Rain outside reference range");
        }
      }
      if (soil && signal?.quality === "noisy") text += " " + warn("Noisy");
      if (soil && signal?.quality === "insufficient" && signal.filtered != null)
        text += " " + warn("Sparse");
    } else {
      text =
        k === "humidity_percent"
          ? fixed(raw, 1) + "% RH"
          : fixed(raw, 1) + " " + fields[k][3];
    }
    group.lines[
      soil || rain
        ? 1
        : k === "temperature_c" || k === "humidity_percent"
          ? 0
          : 2
    ].push(measure(name, text, soil || rain || typeof raw !== "number"));
  }
  return (
    Array.from(
      groups.values(),
      (g) =>
        g.lines
          .filter((l) => l.length)
          .map(
            (l) =>
              `<div class="signalLine">${l.join('<span class="separator"> · </span>')}</div>`,
          )
          .join("") + (g.at ? freshness(g.at, g.stale) : ""),
    ).join("") +
    (provisional.length
      ? `<small>Provisional ${provisional.join(" and ")} calibration</small>`
      : "") +
    limits.map((s) => "<small>" + warn(s) + "</small>").join("")
  );
}
function nodeCells(n: Station) {
  const name = displayName(n);
  const all = available(n);
  return [
    `<a href="#node/${encodeURIComponent(n.node)}">${escapeText(n.node)}</a>` +
      (name ? `<small>${escapeText(name)}</small>` : ""),
    age(n.last_seen, true),
    summary(n, "MOT", all),
    summary(n, "ENV", all),
    (n.maintenance
      ? escapeText(maintenanceLabel(n.maintenance)) +
        "<small>" +
        reporting(n) +
        "</small>"
      : reporting(n)) +
      "<small>" +
      faults(n) +
      "</small>",
  ];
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
  const status = connectivity(n, failed || !stats?.mqtt);
  return status === "Reporting"
    ? '<span class="ok">Reporting</span>'
    : warn(status);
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
  if (view !== "overview") {
    inventory.leave();
    geography.update(view, nodes, stats.maps, stats.now, failed || !stats.mqtt);
  }
  const focused = document.activeElement as HTMLElement;
  const timeFocus = el("nodes").contains(focused)
    ? undefined
    : focused.dataset?.time;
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
    inventory.update(nodes, sites, failed || !stats.mqtt);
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
