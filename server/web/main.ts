type Reading = {
  at: number;
  stale: boolean;
  session: string;
  data: Record<string, unknown>;
};
type Station = {
  node: string;
  site: string;
  state: string;
  source: string;
  last_seen: number | null;
  last_valid: Record<string, number>;
  meta?: { capabilities?: Record<string, boolean> };
  latest: Record<string, Reading>;
};
type Stats = Record<string, number> & { mqtt: boolean };
type MotionEvent = {
  node: string;
  at: number;
  impacts: number;
  vibrations: number;
  peak_g: number;
};
type Bucket = {
  at: number;
  end: number;
  low: number | null;
  high: number | null;
  missing: number;
  suspect: number;
  impacts: number;
  vibrations: number;
};
const fields: Record<string, [string, string, string, string, number]> = {
  peak_g: ["MOT", "accelerometer", "Peak", "g", 3],
  rms_g: ["MOT", "accelerometer", "RMS", "g", 3],
  roll_deg: ["MOT", "accelerometer", "Roll", "°", 2],
  pitch_deg: ["MOT", "accelerometer", "Pitch", "°", 2],
  temperature_c: ["ENV", "air_temperature", "Temperature", "°C", 2],
  humidity_percent: ["ENV", "relative_humidity", "Humidity", "%", 1],
  rain_raw: ["ENV", "surface_wetness", "Rain", "ADC counts", 0],
  soil_raw: ["ENV", "soil_moisture", "Soil", "ADC counts", 0],
  pressure_hpa: ["ENV", "pressure", "Pressure", "hPa", 2],
  latitude_deg: ["POS", "location", "Latitude", "°", 5],
  longitude_deg: ["POS", "location", "Longitude", "°", 5],
  altitude_m: ["POS", "location", "Altitude", "m", 1],
  horizontal_accuracy_m: ["POS", "location", "Accuracy", "m", 1],
  battery_pct: ["HEALTH", "battery", "Battery", "%", 0],
};
const el = (id: string) => document.getElementById(id)!;
const select = (id: string) => el(id) as HTMLSelectElement;
const station = select("station"),
  field = select("field"),
  range = select("range");
const escapeText = (s: unknown) =>
  String(s)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
const warn = (s: string) => '<span class="warn">' + escapeText(s) + "</span>";
const when = (at: number | null) =>
  at ? new Date(at).toLocaleString() : "Never";
const label = (s: string) =>
  s.charAt(0).toUpperCase() + s.slice(1).replaceAll("_", " ");
const table = (headers: string[], rows: string[][], empty: string) =>
  rows.length
    ? "<table><thead><tr>" +
      headers.map((h) => '<th scope="col">' + h + "</th>").join("") +
      "</tr></thead><tbody>" +
      rows
        .map(
          (row) =>
            "<tr>" +
            row
              .map(
                (v, i) =>
                  '<td data-label="' +
                  headers[i] +
                  '"><div>' +
                  v +
                  "</div></td>",
              )
              .join("") +
            "</tr>",
        )
        .join("") +
      "</tbody></table>"
    : empty;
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
const available = (n: Station) =>
  Object.keys(fields).filter((k) => {
    const [kind, cap] = fields[k];
    return n.meta?.capabilities?.[cap] ?? k in (n.latest[kind]?.data ?? {});
  });
function value(n: Station, k: string) {
  const [kind, , , unit, precision] = fields[k],
    r = n.latest[kind],
    v = r?.data[k];
  if (typeof v === "number") return v.toFixed(precision) + " " + unit;
  if (v === null && kind !== "HEALTH" && kind !== "POS")
    return (
      warn("Invalid") +
      (n.last_valid[k]
        ? "<small>Last valid " + when(n.last_valid[k]) + "</small>"
        : "")
    );
  return "No reading";
}
function state(n: Station, kind: string) {
  const r = n.latest[kind];
  if (!r) return "";
  if (failed || !stats?.mqtt || r.stale) return warn("Stale");
  return "Current";
}
function summary(n: Station, kind: string) {
  const keys = available(n).filter(
    (k) => fields[k][0] === kind && (kind !== "MOT" || k.endsWith("_g")),
  );
  if (!keys.length)
    return n.meta?.capabilities?.[
      kind === "MOT" ? "accelerometer" : "pressure"
    ] === false && kind === "MOT"
      ? "Unsupported"
      : "Unknown";
  return (
    keys.map((k) => fields[k][2] + " " + value(n, k)).join("<br>") +
    "<small>" +
    state(n, kind) +
    "</small>"
  );
}
function faults(n: Station) {
  const m = n.latest.MOT?.data,
    h = n.latest.HEALTH?.data ?? {},
    g = (
      (n.latest.HB?.at ?? 0) > (n.latest.HEALTH?.at ?? 0)
        ? n.latest.HB.data.health
        : (h.health ?? h)
    ) as Record<string, unknown>;
  return [
    m?.i2c_fault && "I²C fault",
    m?.overrun && "Overrun",
    m?.valid === true && m?.vibration_active && "Vibration active",
    g.serial_connected === false && "Serial disconnected",
    g.heartbeat_missing && "Heartbeat missing",
    g.motion_stale && "Motion stale",
    g.environment_stale && "Environment stale",
    ...Object.entries(
      (g.environment_fields_stale ?? {}) as Record<string, boolean>,
    )
      .filter(([, v]) => v)
      .map(([k]) => label(k) + " stale"),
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
function render() {
  const page = location.hash.split("/")[0].slice(1);
  const view = ["system", "node"].includes(page) ? page : "overview";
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
  if (!stats) return;
  if (view === "system") {
    el("stats").innerHTML =
      "<dl>" +
      pairs({
        MQTT: stats.mqtt ? "Connected" : "Disconnected",
        "Uptime (s)": stats.uptime_s,
        "Messages/s since start": stats.messages_per_second.toFixed(2),
        Received: stats.received,
        Stored: stats.stored,
        Duplicates: stats.duplicates,
        "Identity conflicts": stats.conflicts,
        Malformed: stats.malformed,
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
        when(n.last_seen),
        summary(n, "MOT"),
        summary(n, "ENV"),
        reporting(n) + "<small>" + faults(n) + "</small>",
      ]),
      "No nodes have reported.",
    );
    el("events").innerHTML = table(
      ["Node", "Count observed", "Impact count", "Vibration starts", "Peak"],
      events.map((e) => [
        '<a href="#node/' + e.node + '">' + e.node + "</a>",
        when(e.at),
        String(e.impacts),
        String(e.vibrations),
        e.peak_g.toFixed(3) + " g",
      ]),
      "No recorded events.",
    );
    if (focus >= 0)
      el("overview")
        .querySelectorAll("a")
        [focus]?.focus({ preventScroll: true });
  } else {
    options(
      station,
      nodes.map((n) => n.node),
    );
    const target = location.hash.split("/")[1];
    if (nodes.some((n) => n.node === target)) station.value = target;
    const n = nodes.find((n) => n.node === station.value);
    const keys = n ? available(n) : [];
    options(field, keys, (k) => fields[k][2] + " (" + fields[k][3] + ")");
    el("history").hidden = !keys.length;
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
      when(n.last_seen) +
      "</p>" +
      faults(n) +
      table(
        ["Measurement", "Reading", "Source time", "Freshness"],
        keys.map((k) => {
          const [kind, , title] = fields[k],
            r = n.latest[kind];
          return [
            title,
            value(n, k),
            r ? when(r.at) : "—",
            typeof r?.data[k] === "number" ? state(n, kind) : "Unknown",
          ];
        }),
        "Sensor availability unknown.",
      ) +
      (disabled.length
        ? "<p>Unsupported or unavailable · " + disabled.join(", ") + "</p>"
        : "");
    el("diagnostics").innerHTML =
      "<h2>Diagnostics</h2><dl>" +
      pairs({
        Source: n.source || "Unknown",
        Site: n.site || "Unknown",
        ...Object.fromEntries(
          ["HEALTH", "HB"]
            .filter((k) => n.latest[k])
            .map((k) => [
              k,
              {
                time: when(n.latest[k].at),
                session: n.latest[k].session,
                ...n.latest[k].data,
              },
            ]),
        ),
      }) +
      "</dl>";
    if (!failed) void chart();
  }
}
async function get<T>(path: string, timeout = 8000): Promise<T> {
  const controller = new AbortController(),
    timer = setTimeout(() => controller.abort(), timeout);
  try {
    const r = await fetch("/api/v1/" + path, { signal: controller.signal });
    if (!r.ok) throw Error();
    return await r.json();
  } finally {
    clearTimeout(timer);
  }
}
let timer = 0,
  polling = false;
async function poll() {
  if (polling) return;
  clearTimeout(timer);
  polling = true;
  try {
    const s = await get<Stats>("system");
    const list = await get<Station[]>("nodes");
    while (list.length % 100 === 0 && list.length && list.length < 1000) {
      const next = await get<Station[]>(
        "nodes?after=" + list[list.length - 1].node,
      );
      if (!next.length) break;
      list.push(...next);
    }
    events = await get<MotionEvent[]>("events");
    nodes = list;
    stats = s;
    failed = false;
    el("sync").textContent = "Updated " + new Date(s.now).toLocaleTimeString();
  } catch {
    failed = true;
    el("sync").textContent = "Update failed";
  } finally {
    polling = false;
    timer = window.setTimeout(poll, document.hidden ? 30000 : 3000);
  }
  render();
}
let series: Bucket[] = [],
  key = "",
  until = 0,
  full = 0,
  busy = false;
function selection() {
  return [station.value, field.value, range.value].join("/");
}
async function chart() {
  if(!stats||!field.value)return
  const current = selection();
  if (current !== key) {
    series = [];
    key = current;
    until = full = 0;
    el("plot").textContent = "Loading history…";
    el("chartStatus").textContent = "";
  }
  const span = +range.value * 1000,
    width = Math.ceil(span / 500),
    to = stats.now + 1,
    from = to - span;
  const base = "node=" + station.value + "&field=" + field.value + "&to=" + to;
  (el("export") as HTMLAnchorElement).href =
    "/api/v1/export.csv?" + base + "&from=" + from;
  if (busy || until === to) return;
  busy = true;
  const reload = !until || to - full > 300000;
  const start = reload
    ? from
    : Math.max(from, Math.floor((until - 60000) / width) * width);
  try {
    const data = await get<Bucket[]>(
      "history?" + base + "&width=" + width + "&from=" + start,
      22000,
    );
    if (current !== selection()) return;
    series = [...series.filter((b) => b.at < start && b.end >= from), ...data];
    until = to;
    if (reload) full = to;
    draw();
  } catch {
    if (current === selection())
      el("chartStatus").textContent =
        "History unavailable. Any displayed chart is stale.";
  } finally {
    busy = false;
    if (current !== selection() && field.value) void chart();
  }
}
function draw() {
  const plot = el("plot"),
    status = el("chartStatus");
  const valid = series.filter((b) => b.low != null && b.high != null);
  if (!valid.length) {
    plot.textContent = series.length
      ? "No valid measurements in this range."
      : "No historical data in this range.";
    status.textContent = "";
    return;
  }
  const span = +range.value * 1000,
    W = Math.max(300, plot.clientWidth),
    H = 260,
    L = 72,
    R = W - 12;
  const min = Math.min(...valid.map((b) => b.low!)),
    max = Math.max(...valid.map((b) => b.high!)),
    delta = max - min || 1;
  const x = (t: number) => L + (R - L) * Math.max(0, 1 - (until - t) / span),
    y = (v: number) => H - 38 - ((v - min) / delta) * (H - 60);
  const [kind, , title, unit, precision] = fields[field.value];
  const parts: string[] = [];
  for (let i = 0; i <= (max === min ? 0 : 4); i++) {
    const v = min + (i * delta) / 4;
    parts.push(
      `<line x1="${L}" x2="${R}" y1="${y(v)}" y2="${y(v)}"/><text text-anchor="end" x="${L - 7}" y="${y(v) + 4}">${v.toFixed(precision)}</text>`,
    );
  }
  const ticks = W < 500 ? 2 : 5;
  for (let i = 0; i <= ticks; i++) {
    const t = until - span + (i * span) / ticks;
    const time = new Date(t).toLocaleString(
      undefined,
      span > 86400000
        ? { month: "short", day: "numeric" }
        : { hour: "numeric", minute: "2-digit" },
    );
    parts.push(
      `<text x="${x(t)}" y="250" text-anchor="${i === ticks ? "end" : i ? "middle" : "start"}">${time}</text>`,
    );
  }
  for (const b of valid) {
    const cx = x(b.end),
      top = y(b.high!),
      bottom = y(b.low!);
    parts.push(
      `<path stroke="currentColor" stroke-width="2" stroke-linecap="round" d="M${cx} ${top}V${bottom + 0.25}"><title>${when(b.end)} · ${b.low}–${b.high} ${unit}</title></path>`,
    );
    if (b.impacts || b.vibrations)
      parts.push(
        `<circle cx="${cx}" cy="${top - 6}" r="3"><title>${b.impacts} impacts · ${b.vibrations} vibration starts</title></circle>`,
      );
  }
  const description =
    title +
    " · " +
    min.toFixed(precision) +
    " to " +
    max.toFixed(precision) +
    " " +
    unit;
  plot.innerHTML = `<svg role="img" aria-label="${description}" viewBox="0 0 ${W} ${H}">${parts.join("")}</svg>`;
  status.textContent =
    description +
    (kind === "MOT"
      ? " · " +
        series.reduce((s, b) => s + b.impacts, 0) +
        " impacts · " +
        series.reduce((s, b) => s + b.vibrations, 0) +
        " vibration starts (dots)"
      : "") +
    (series.some((b) => b.suspect) ? " · Includes suspect timestamps" : "");
}
station.onchange = () => (location.hash = "node/" + station.value);
field.onchange = range.onchange = () => void chart();
window.onhashchange = render;
window.onresize = () => {
  if (!el("node").hidden && series.length) draw();
};
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) void poll();
});
render();
void poll();
