import { axis, local, zone } from "./time";
import { rangeLabel } from "./ui";
import type { Station } from "./main";
type Field = [string, string, string, number];
type Bucket = {
  pairs?: {
    at: number;
    raw: number | null;
    filtered: number | null;
    raw_range?: string;
    filtered_range?: string;
    break?: boolean;
  }[];
  break?: boolean;
  steps?: { at: number; value: number | null }[];
  profile_version?: number;
  soil_references?: {
    dry: number;
    wet: number;
    provisional: boolean;
    first: number;
  };
  low_range?: string;
  high_range?: string;
  out_of_range?: boolean;
  at: number;
  end: number;
  low: number | null;
  high: number | null;
  low_at?: number;
  high_at?: number;
  impact_at?: number;
  vibration_at?: number;
  impacts: number;
  vibrations: number;
  missing: number;
  suspect: number;
};
type Line = { node: string; field: string; values: Bucket[] };
const metrics: Field[] = [
  ["peak_g", "Peak acceleration", "g", 3],
  ["rms_g", "RMS acceleration", "g", 3],
  ["roll_deg", "Roll", "°", 2],
  ["pitch_deg", "Pitch", "°", 2],
];
const maxNodes = 4;
type Point = { at: number; value: number; split: boolean; diagnostic?: string };
function reference(b: Bucket, status?: string) {
  const label = rangeLabel(status),
    r = b.soil_references;
  if (!label) return "";
  return (
    " · " +
    label +
    (r
      ? ` · Dry ${r.dry} / wet ${r.wet} · ${r.provisional ? "Provisional " : ""}v${b.profile_version}`
      : "")
  );
}
function samples(line: Line, from: number, gap: number) {
  const points: Point[] = [];
  let split = true;
  let version: number | undefined;
  for (const b of line.values) {
    if (version !== b.profile_version) split = true;
    version = b.profile_version;
    if (b.pairs) {
      for (const pair of b.pairs) {
        if (pair.at < from) continue;
        const value = line.field === "soil_raw" ? pair.raw : pair.filtered;
        if (value == null) {
          split = true;
          continue;
        }
        points.push({
          at: pair.at,
          value,
          split: split || !!pair.break,
          diagnostic: reference(
            b,
            line.field === "soil_raw" ? pair.raw_range : pair.filtered_range,
          ),
        });
        split = false;
      }
      continue;
    }
    if (b.steps) {
      for (const { at, value } of b.steps) {
        if (at < from) continue;
        if (value === null) {
          split = true;
          continue;
        }
        const prev = points[points.length - 1];
        points.push({ at, value, split: split || !prev || at - prev.at > gap });
        split = false;
      }
      continue;
    }
    if (b.low === null || b.high === null) {
      split = true;
      continue;
    }
    const a = b.low_at ?? b.end,
      z = b.high_at ?? b.end;
    const pair = [
      { at: a, value: b.low, diagnostic: reference(b, b.low_range) },
    ];
    if (a !== z || b.high !== b.low)
      pair.push({
        at: z,
        value: b.high,
        diagnostic: reference(b, b.high_range),
      });
    pair.sort((a, b) => a.at - b.at);
    for (const p of pair) {
      if (p.at < from) continue;
      const last = points[points.length - 1];
      points.push({
        ...p,
        split:
          split ||
          !!b.break ||
          !!b.missing ||
          !!b.suspect ||
          !last ||
          p.at - last.at > gap,
      });
      split = false;
    }
    split = !!b.missing || !!b.suspect;
  }
  return points;
}
const motion: Field = ["motion", "Peak + RMS (g)", "g", 3];
function choices(control: HTMLSelectElement, items: string[][]) {
  if (
    items.length === control.length &&
    items.every(([v], i) => control.options[i].value === v)
  )
    return;
  const old = control.value;
  control.replaceChildren(...items.map(([v, label]) => new Option(label, v)));
  if (items.some(([v]) => v === old)) control.value = old;
}
function count(n: number, s: string) {
  return n + " " + s + (n === 1 ? "" : "s");
}
export class HistoryChart {
  private comparing = false;
  private checked = new Set<string>();
  private colors = new Map<string, number>();
  private list: HTMLFieldSetElement;
  private toggle: HTMLButtonElement;
  private get selectedNodes() {
    return this.comparing
      ? this.stations.filter((s) => this.checked.has(s.node)).map((s) => s.node)
      : [this.node.value];
  }
  private configure() {
    this.fields = this.comparing ? [...metrics, ...this.extra] : [motion];
    choices(
      this.field,
      this.fields.map(([v, label]) => [v, label]),
    );
    this.toggle.hidden = this.stations.length < 2 && !this.comparing;
    this.toggle.setAttribute("aria-pressed", String(this.comparing));
    this.field.parentElement!.hidden = !this.comparing;
    this.node.parentElement!.hidden =
      this.comparing || this.stations.length === 1;
    this.list.hidden = !this.comparing;
    if (!this.comparing) return;
    const ids = this.stations.map((s) => s.node);
    for (const id of this.checked)
      if (!ids.includes(id)) this.checked.delete(id);
    if (this.list.dataset.ids !== ids.join("|")) {
      this.list.dataset.ids = ids.join("|");
      this.list.replaceChildren();
      const legend = document.createElement("legend");
      legend.textContent = "Nodes (up to four)";
      this.list.append(legend);
      for (const id of ids) {
        const label = document.createElement("label"),
          box = document.createElement("input");
        box.type = "checkbox";
        box.value = id;
        box.checked = this.checked.has(id);
        box.onchange = () => {
          if (box.checked) this.checked.add(id);
          else this.checked.delete(id);
          this.configure();
          void this.refresh();
        };
        label.append(box, id);
        this.list.append(label);
      }
    }
    const selected = this.selectedNodes;
    for (const input of this.list.querySelectorAll("input"))
      input.disabled = !input.checked && selected.length >= maxNodes;
    for (const id of this.colors.keys())
      if (!selected.includes(id)) this.colors.delete(id);
    for (const id of selected)
      if (!this.colors.has(id)) {
        const used = new Set(this.colors.values());
        this.colors.set(
          id,
          [0, 1, 2, 3].find((i) => !used.has(i))!,
        );
      }
  }
  get seconds() {
    return +this.range.value;
  }
  onRange?: () => void;

  private node: HTMLSelectElement;
  private field: HTMLSelectElement;
  private range: HTMLSelectElement;
  private scale: HTMLInputElement;
  private plot: HTMLElement;
  private status: HTMLElement;
  private inspect: HTMLElement;
  private fields: Field[] = [];
  private extra: Field[] = [];
  private stations: Station[] = [];
  private time = 0;
  private until = 0;
  private full = 0;
  private lastSeen = "";
  private key = "";
  private lines: Line[] = [];
  private controller?: AbortController;
  private failed = false;
  private cursor?: number;
  constructor(
    private root: HTMLElement,
    private overview: boolean,
  ) {
    root.innerHTML = `<h2>${overview ? "Motion history" : "History"}</h2>
 <div class="line">
 <button type="button" hidden>Compare nodes</button>
 <label>Node <select></select></label>
 <label class="measurement">Measurement <select></select></label>
 <label>Range <select><option value="60">1 min</option><option value="300">5 min</option><option value="900" selected>15 min</option><option value="3600">1 hour</option><option value="21600">6 hours</option><option value="86400">24 hours</option><option value="604800">7 days</option></select></label>
 <label><input type="checkbox"> Log scale</label>
 <span class="exports"></span></div>
 <fieldset hidden></fieldset>
 <div class="plot" tabindex="0" aria-label="Inspect chart with left and right arrow keys"></div>
 <div class="legend"></div><output></output>`;
    [this.node, this.field, this.range] = root.querySelectorAll("select");
    this.scale = root.querySelector("input")!;
    this.toggle = root.querySelector("button")!;
    this.list = root.querySelector("fieldset")!;
    this.toggle.onclick = () => {
      this.comparing = !this.comparing;
      if (this.comparing && !this.checked.size) {
        this.checked.add(this.node.value);
        const other = this.stations.find((s) => s.node !== this.node.value);
        if (other) this.checked.add(other.node);
      }
      this.configure();
      void this.refresh();
    };
    this.plot = root.querySelector(".plot")!;
    this.status = root.querySelector(".legend")!;
    this.inspect = root.querySelector("output")!;
    this.field.parentElement!.hidden = overview;
    this.node.onchange =
      this.field.onchange =
      this.range.onchange =
        () => {
          this.onRange?.();
          void this.refresh();
        };
    this.scale.onchange = () => this.draw();
    new ResizeObserver(() => {
      if (this.plot.clientWidth && this.lines.length) this.draw();
    }).observe(this.plot);
  }
  update(stations: Station[], fields: Field[], time: number, failed: boolean) {
    this.stations = stations;
    this.extra = fields;
    this.time = time;
    this.failed = failed;
    this.fields = this.overview
      ? [motion]
      : fields.some(([k]) => k === "peak_g")
        ? [motion, ...fields]
        : fields;
    this.root.hidden = !stations.length || !this.fields.length;
    if (this.root.hidden) {
      this.controller?.abort();
      return;
    }
    choices(
      this.node,
      stations.map((n) => [n.node, n.node]),
    );
    this.node.parentElement!.hidden = !this.overview || stations.length === 1;
    if (this.overview) this.configure();
    choices(
      this.field,
      this.fields.map(([v, name]) => [v, name]),
    );
    void this.refresh();
  }
  private get span() {
    return +this.range.value * 1000;
  }
  private get selected() {
    return this.fields.find((f) => f[0] === this.field.value)!;
  }
  private async refresh() {
    const field = this.field.value,
      node = this.node.value;
    const ids = this.selectedNodes;
    const key = [this.comparing, ...ids, field, this.span].join("/");
    // Both lines and the difference come from a single SQLite snapshot.
    const names =
      field === "motion"
        ? ["peak_g", "rms_g"]
        : [field === "soil_compare" ? "soil_raw" : field];
    const adc = ["soil_compare", "soil_raw", "soil_filtered"].includes(field);
    this.scale.parentElement!.hidden = this.selected[2] !== "g";
    if (key !== this.key) {
      this.controller?.abort();
      this.controller = undefined;
      this.key = key;
      this.until = this.full = 0;
      this.lines = [];
      this.cursor = undefined;
      this.plot.textContent = "Loading history…";
      this.inspect.textContent = this.status.textContent = "";
    }
    if (!ids.length) {
      this.plot.textContent = "Select a node to compare.";
      return;
    }
    const to = this.time + 1,
      from = to - this.span,
      width = Math.ceil(this.span / 500);
    const seen = ids
      .map((id) => {
        const latest = this.stations.find((s) => s.node === id)?.latest;
        return (
          (adc ||
          field === "rain_state" ||
          field === "soil_relative_percent" ||
          field in (latest?.ENV?.fields ?? {})
            ? latest?.ENV
            : field === "motion" || field === "inclination_deg"
              ? latest?.MOT
              : Object.values(latest ?? {}).find((r) => field in r.data)
          )?.seen ?? 0
        );
      })
      .join("/");
    const exports = this.root.querySelector<HTMLElement>(".exports")!;
    exports.hidden = field === "inclination_deg";
    if (!this.overview) {
      if (exports.childElementCount !== names.length)
        exports.replaceChildren(
          ...names.map(() => document.createElement("a")),
        );
      names.forEach((name, i) => {
        const a = exports.children[i] as HTMLAnchorElement;
        a.textContent = adc
          ? "Raw + filtered CSV"
          : names.length === 1
            ? "Export CSV"
            : (i ? "RMS" : "Peak") + " CSV";
        a.href =
          "/api/v1/export.csv?" +
          new URLSearchParams({
            node,
            field: name,
            from: String(from),
            to: String(to),
          });
      });
    }
    if (this.failed) {
      this.status.textContent = "Server unavailable. History may be stale.";
      return;
    }
    if (this.controller || this.until === to) return;
    const reload = !this.until || to - this.full >= 300000 || to < this.until;
    if (!reload && this.lastSeen === seen) {
      this.until = to;
      this.lines.forEach(
        (l) => (l.values = l.values.filter((b) => b.end >= from)),
      );
      this.draw();
      return;
    }
    const start = reload
      ? from
      : Math.max(
          from,
          Math.floor((this.until - Math.min(this.span / 10, 60000)) / width) *
            width,
        );
    const controller = new AbortController();
    this.controller = controller;
    const timer = setTimeout(() => controller.abort(), 22000);
    try {
      const lines = await Promise.all(
        ids.flatMap((node, index) =>
          names.map(async (name) => {
            const previous = this.lines.find(
              (l) => l.field === name && l.node === node,
            );
            if (
              !reload &&
              previous &&
              this.lastSeen.split("/")[index] === seen.split("/")[index]
            ) {
              return {
                ...previous,
                values: previous.values.filter((b) => b.end >= from),
              };
            }
            const response = await fetch(
              "/api/v1/history?" +
                new URLSearchParams({
                  node,
                  field: name,
                  width: String(width),
                  from: String(start),
                  to: String(to),
                  times: "1",
                  ...(adc ? { pairs: "1" } : {}),
                }),
              { signal: controller.signal },
            );
            if (!response.ok) throw Error();
            const values: Bucket[] = await response.json();
            return {
              node,
              field: name,
              values: [
                ...(previous?.values ?? []).filter(
                  (b) => b.at < start && b.end >= from,
                ),
                ...values,
              ],
            };
          }),
        ),
      );
      if (controller !== this.controller) return;
      this.lines = lines;
      this.until = to;
      this.lastSeen = seen;
      if (reload) this.full = to;
      this.draw();
    } catch {
      controller.abort();
      if (this.controller === controller) {
        this.lastSeen = "";
        this.status.textContent =
          "History unavailable. Any displayed chart is stale.";
        if (!this.lines.length) this.plot.textContent = "";
      }
    } finally {
      clearTimeout(timer);
      if (this.controller === controller) this.controller = undefined;
    }
  }
  private draw() {
    if (!this.lines.length || !this.plot.clientWidth) return;
    const primary = this.comparing
      ? this.lines.flatMap((l) => l.values)
      : this.lines[0].values;
    const compared = this.comparing;
    const both = this.field.value === "soil_compare";
    const lines = both
      ? [this.lines[0], { ...this.lines[0], field: "soil_filtered" }]
      : this.lines;
    const origin = (line: Line) =>
      this.stations.find((s) => s.node === line.node)?.latest.MOT?.basis ===
      "received_at"
        ? "gateway receipt"
        : "sample time";
    const color = (line: Line) =>
      compared
        ? "series" + this.colors.get(line.node)
        : line.field === "soil_filtered"
          ? "soilFiltered"
          : line.field === "soil_raw"
            ? "soilRaw"
            : line.field === "rms_g"
              ? "rms"
              : "peak";
    const top = compared ? 24 * this.lines.length + 6 : 32;
    const points = lines.flatMap((l) =>
      l.values.flatMap((b) =>
        b.pairs
          ? b.pairs.flatMap((p) => {
              const v = l.field === "soil_raw" ? p.raw : p.filtered;
              return v == null ? [] : [v];
            })
          : b.low === null || b.high === null
            ? []
            : [b.low, b.high],
      ),
    );
    const [, , unit, precision] = this.selected;
    const rain = this.field.value === "rain_state";
    const soil = this.field.value === "soil_relative_percent";
    const log = this.scale.checked && unit === "g";
    const event =
      unit === "g" ||
      (unit === "°" && ["roll_deg", "pitch_deg"].includes(this.field.value));
    const totals = (buckets: Bucket[]) =>
      count(
        buckets.reduce((s, b) => s + b.impacts, 0),
        "impact",
      ) +
      " · " +
      count(
        buckets.reduce((s, b) => s + b.vibrations, 0),
        "vibration start",
      );
    if (!points.length) {
      this.plot.textContent =
        rain && primary.length
          ? "Rain plate state unknown in this range."
          : primary.length
            ? "No valid measurements in this range."
            : "No historical data in this range.";
      this.inspect.textContent = "";
      this.status.textContent = primary.length && event ? totals(primary) : "";
      this.plot.onpointerdown =
        this.plot.onpointermove =
        this.plot.onkeydown =
          null;
      return;
    }
    const W = this.plot.clientWidth,
      H = 264,
      L = 70,
      R = W - 10;
    const low = Math.min(...points),
      high = Math.max(...points);
    const transform = (v: number) => (log ? Math.log1p(v / 0.001) : v);
    const min = transform(log || rain || soil ? 0 : low),
      max = transform(rain ? 1 : soil ? 100 : high),
      span = max - min || 1;
    const from = this.until - this.span;
    const x = (t: number) => L + (R - L) * Math.max(0, (t - from) / this.span);
    const y = (v: number) =>
      H - 40 - ((transform(v) - min) / span) * (H - 40 - top);
    const parts: string[] = [];
    const fmt = axis(from, this.until);
    const ticks =
      W < 500
        ? new Date(from).toDateString() === new Date(this.until).toDateString()
          ? 2
          : 1
        : 5;
    const digits = Math.min(
      7,
      Math.max(precision, Math.ceil(-Math.log10((high - low || 1) / 4))),
    );
    for (let i = 0; i <= (max === min ? 0 : 4); i += rain ? 4 : 1) {
      const v = log ? Math.expm1((i * span) / 4) * 0.001 : min + (i * span) / 4;
      parts.push(
        `<line x1="${L}" x2="${R}" y1="${y(v)}" y2="${y(v)}"/><text text-anchor="end" x="${L - 6}" y="${y(v) + 4}">${rain ? (v ? "Wet" : "Dry") : soil ? v + "%" : v.toFixed(digits)}</text>`,
      );
    }
    for (let i = 0; i <= ticks; i++) {
      const t = from + (i * this.span) / ticks;
      const time = fmt.format(t);
      parts.push(
        `<text x="${x(t)}" y="250" text-anchor="${i === ticks ? "end" : i ? "middle" : "start"}">${time}</text>`,
      );
    }
    let guides = false;
    if (
      !compared &&
      (both || ["soil_raw", "soil_filtered"].includes(this.field.value))
    ) {
      for (let i = 0; i < primary.length; i++) {
        const b = primary[i],
          r = b.soil_references;
        if (!r) continue;
        while (
          i + 1 < primary.length &&
          primary[i + 1].profile_version === b.profile_version &&
          primary[i + 1].soil_references
        )
          i++;
        const end = primary[i].end;
        if (end <= Math.max(from, r.first)) continue;
        for (const key of ["dry", "wet"] as const) {
          const v = r[key];
          if (v < low || v > high) continue;
          guides = true;
          parts.push(
            `<path stroke="currentColor" opacity=".7" stroke-dasharray="5 4" d="M${x(r.first)} ${y(v)}H${x(end)}"><title>${key} reference ${v} ADC · v${b.profile_version}</title></path>`,
          );
        }
      }
    }
    const info = new Map<number, string[]>();
    const add = (t: number, v: string) => {
      if (t >= from) info.set(t, [...(info.get(t) ?? []), v]);
    };
    const series = lines.map((line, index) => {
      const n = this.stations.find((s) => s.node === line.node);
      const kind =
        event || line.field === "inclination_deg"
          ? "MOT"
          : unit === "%" && line.field === "battery_pct"
            ? "HEALTH"
            : [
                  "latitude_deg",
                  "longitude_deg",
                  "altitude_m",
                  "horizontal_accuracy_m",
                  "hdop",
                  "satellites",
                  "fix_quality",
                ].includes(line.field)
              ? "POS"
              : "ENV";
      const ttl = n?.latest[kind]?.ttl_ms ?? (kind === "MOT" ? 5000 : 15000);
      const gap = Math.max(
        2.5 * Math.ceil(this.span / 500),
        kind === "MOT" ? 2500 : ttl,
      );
      const data = samples(line, from, gap);
      const name = compared
        ? line.node
        : both
          ? index
            ? "Filtered"
            : "Raw"
          : line.field === "rms_g"
            ? "RMS"
            : line.field === "peak_g"
              ? "Peak"
              : this.selected[1].split(" (")[0];
      let path = "";
      data.forEach((p, i) => {
        const X = x(p.at),
          Y = y(p.value);
        path += p.split
          ? "M" + X + " " + Y
          : rain ||
              ["battery_pct", "satellites", "fix_quality"].includes(line.field)
            ? "H" + X + "V" + Y
            : "L" + X + " " + Y;
        if (p.split && (!data[i + 1] || data[i + 1].split)) path += "v0.25";
        add(
          p.at,
          name +
            " " +
            (rain
              ? p.value
                ? "Wet"
                : "Dry"
              : (soil
                  ? p.value.toFixed(1)
                  : line.field === "inclination_deg"
                    ? p.value.toFixed(2)
                    : p.value) +
                " " +
                unit) +
            (p.diagnostic ?? ""),
        );
      });
      parts.push(
        `<path class="${color(line)}" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" fill="none" d="${path}"/>`,
      );
      if (event && (compared || !index)) {
        const row = compared ? 7 + index * 24 : 7;
        for (const b of line.values) {
          const mark = (
            time: number | undefined,
            vib: boolean,
            num: number,
          ) => {
            if (time == null || time < from) return;
            const text =
              line.node +
              " · " +
              count(num, vib ? "vibration start" : "impact") +
              " observed in bucket";
            add(time, text);
            const cy = vib ? row + 10 : row;
            const cls = compared ? color(line) : vib ? "vibration" : "impact";
            const shape = vib
              ? `<path class="${cls}" d="M${x(time)} ${cy - 5}l5 9h-10Z"><title>${text}</title></path>`
              : `<circle class="${cls}" cx="${x(time)}" cy="${cy}" r="3.5"><title>${text}</title></circle>`;
            parts.push(shape);
          };
          mark(b.impact_at, false, b.impacts);
          mark(b.vibration_at, true, b.vibrations);
        }
      }
      return { name, line, data, gap };
    });
    const desc = rain
      ? this.node.value
      : (compared ? this.selected[1] : this.node.value) +
        " · " +
        low.toFixed(precision) +
        " to " +
        high.toFixed(precision) +
        " " +
        unit;
    this.plot.innerHTML = `<svg role="img" aria-label="${desc}" viewBox="0 0 ${W} ${H}">${parts.join("")}<line class="cursor" y1="0" y2="224" visibility="hidden"/></svg>`;
    const legend = series
      .map(
        ({ name, line, data }) =>
          `<b class="${color(line)}">${name}</b>${compared ? " (" + origin(line) + ")" + (event ? " · " + totals(line.values) : "") : ""}${data.length ? "" : " — no readings"}`,
      )
      .join(" · ");
    this.status.innerHTML =
      legend +
      " · " +
      desc +
      " · " +
      zone +
      (guides ? " · Dashed lines show calibration references" : "") +
      (primary.some((b) => b.out_of_range)
        ? " · Includes readings outside the reference range"
        : "") +
      (event
        ? " · ● Impact · ▲ Vibration start" +
          (compared ? "" : " · " + totals(primary))
        : "") +
      (log ? " · Log scale, 0.001 g offset" : "") +
      (primary.some((b) => b.suspect)
        ? " · Includes receipt-time estimates"
        : "") +
      (compared
        ? "<small>Observation clocks differ. Markers follow the node order above.</small>"
        : "");
    const times = [...info.keys()].sort((a, b) => a - b);
    const display = (at: number) => {
      this.cursor = at;
      const cursor = this.plot.querySelector(".cursor")!;
      cursor.setAttribute("visibility", "visible");
      cursor.setAttribute("x1", String(x(at)));
      cursor.setAttribute("x2", String(x(at)));
      const readings = [...info.get(at)!];
      if (both) {
        const raw = series[0].data.find((p) => p.at === at);
        const filtered = series[1].data.find((p) => p.at === at);
        if (raw && filtered)
          readings.push(
            "Raw − filtered " + (raw.value - filtered.value) + " counts",
          );
        else if (!filtered) readings.push("Filtered unavailable");
      }
      for (const { name, data, gap } of series) {
        if (!compared || data.some((p) => p.at === at)) continue;
        const nearest = data.reduce<Point | undefined>(
          (a, b) => (!a || Math.abs(b.at - at) < Math.abs(a.at - at) ? b : a),
          undefined,
        );
        const delta = nearest ? nearest.at - at : Infinity;
        readings.push(
          name +
            " " +
            (nearest && Math.abs(delta) <= gap / 2
              ? nearest.value +
                " " +
                unit +
                " (" +
                (delta > 0 ? "+" : "") +
                delta +
                " ms)" +
                (nearest.diagnostic ?? "")
              : "— no reading"),
        );
      }
      this.inspect.textContent = local(at) + " · " + readings.join(" · ");
    };
    const clear = () => {
      this.cursor = undefined;
      this.inspect.textContent = "";
      this.plot.querySelector(".cursor")?.setAttribute("visibility", "hidden");
    };
    if (this.cursor !== undefined && info.has(this.cursor))
      display(this.cursor);
    else clear();
    this.plot.onpointerdown = this.plot.onpointermove = (e) => {
      if (!times.length) return;
      const px = e.clientX - this.plot.getBoundingClientRect().left;
      const nearest = times.reduce((a, b) =>
        Math.abs(px - x(a)) <= Math.abs(px - x(b)) ? a : b,
      );
      if (Math.abs(px - x(nearest)) > 18) clear();
      else display(nearest);
    };
    this.plot.onkeydown = (e) => {
      if (e.key === "Escape") clear();
      if (!times.length || !["ArrowLeft", "ArrowRight"].includes(e.key)) return;
      e.preventDefault();
      const i = this.cursor === undefined ? -1 : times.indexOf(this.cursor);
      display(
        times[
          Math.max(
            0,
            Math.min(times.length - 1, i + (e.key === "ArrowRight" ? 1 : -1)),
          )
        ],
      );
    };
  }
}
