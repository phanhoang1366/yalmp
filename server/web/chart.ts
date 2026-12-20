import type { Station } from "./main";
type Field = [string, string, string, number];
type Bucket = {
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
type Line = { field: string; values: Bucket[] };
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
function exact(t: number) {
  return new Date(t).toISOString().replace("T", " ").replace("Z", " UTC");
}
export class HistoryChart {
  private node: HTMLSelectElement;
  private field: HTMLSelectElement;
  private range: HTMLSelectElement;
  private scale: HTMLInputElement;
  private plot: HTMLElement;
  private status: HTMLElement;
  private inspect: HTMLElement;
  private fields: Field[] = [];
  private stations: Station[] = [];
  private time = 0;
  private until = 0;
  private full = 0;
  private lastSeen = -1;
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
 <label>Node <select></select></label>
 <label>Measurement <select></select></label>
 <label>Range <select><option value="60">1 min</option><option value="300">5 min</option><option value="900" selected>15 min</option><option value="3600">1 hour</option><option value="21600">6 hours</option><option value="86400">24 hours</option><option value="604800">7 days</option></select></label>
 <label><input type="checkbox"> Log scale</label>
 <span class="exports"></span></div>
 <div class="plot" tabindex="0" aria-label="Inspect chart with left and right arrow keys"></div>
 <div class="legend"></div><output></output>`;
    [this.node, this.field, this.range] = root.querySelectorAll("select");
    this.scale = root.querySelector("input")!;
    this.plot = root.querySelector(".plot")!;
    this.status = root.querySelector(".legend")!;
    this.inspect = root.querySelector("output")!;
    this.field.parentElement!.hidden = overview;
    this.node.onchange =
      this.field.onchange =
      this.range.onchange =
        () => this.refresh();
    this.scale.onchange = () => this.draw();
    new ResizeObserver(() => {
      if (this.plot.clientWidth && this.lines.length) this.draw();
    }).observe(this.plot);
  }
  update(stations: Station[], fields: Field[], time: number, failed: boolean) {
    this.stations = stations;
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
    const key = [node, field, this.span].join("/");
    const names = field === "motion" ? ["peak_g", "rms_g"] : [field];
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
    const to = this.time + 1,
      from = to - this.span,
      width = Math.ceil(this.span / 500);
    const latest = this.stations.find((n) => n.node === node)?.latest;
    const reading =
      field === "motion"
        ? latest?.MOT
        : Object.values(latest ?? {}).find((r) => field in r.data);
    const seen = reading?.seen ?? 0;
    const exports = this.root.querySelector<HTMLElement>(".exports")!;
    if (!this.overview) {
      if (exports.childElementCount !== names.length)
        exports.replaceChildren(
          ...names.map(() => document.createElement("a")),
        );
      names.forEach((name, i) => {
        const a = exports.children[i] as HTMLAnchorElement;
        a.textContent =
          names.length === 1 ? "Export CSV" : (i ? "RMS" : "Peak") + " CSV";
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
        names.map(async (name) => {
          const response = await fetch(
            "/api/v1/history?" +
              new URLSearchParams({
                node,
                field: name,
                width: String(width),
                from: String(start),
                to: String(to),
                times: "1",
              }),
            { signal: controller.signal },
          );
          if (!response.ok) throw Error();
          const values: Bucket[] = await response.json();
          const previous =
            this.lines.find((l) => l.field === name)?.values ?? [];
          return {
            field: name,
            values: [
              ...previous.filter((b) => b.at < start && b.end >= from),
              ...values,
            ],
          };
        }),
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
        this.lastSeen = -1;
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
    const primary = this.lines[0].values;
    const points = this.lines.flatMap((l) =>
      l.values.flatMap((b) =>
        b.low === null || b.high === null ? [] : [b.low, b.high],
      ),
    );
    const [, , unit, precision] = this.selected;
    const log = this.scale.checked && unit === "g";
    const event =
      unit === "g" ||
      (unit === "°" && ["roll_deg", "pitch_deg"].includes(this.field.value));
    const totals =
      count(
        primary.reduce((s, b) => s + b.impacts, 0),
        "impact",
      ) +
      " · " +
      count(
        primary.reduce((s, b) => s + b.vibrations, 0),
        "vibration start",
      );
    if (!points.length) {
      this.plot.textContent = primary.length
        ? "No valid measurements in this range."
        : "No historical data in this range.";
      this.inspect.textContent = "";
      this.status.textContent = primary.length && event ? totals : "";
      return;
    }
    const W = this.plot.clientWidth,
      H = 264,
      L = 70,
      R = W - 10;
    const low = Math.min(...points),
      high = Math.max(...points);
    const transform = (v: number) => (log ? Math.log1p(v / 0.001) : v);
    const min = transform(log ? 0 : low),
      max = transform(high),
      span = max - min || 1;
    const from = this.until - this.span;
    const x = (t: number) => L + (R - L) * Math.max(0, (t - from) / this.span);
    const y = (v: number) => H - 40 - ((transform(v) - min) / span) * (H - 72);
    const parts: string[] = [];
    const ticks = W < 500 ? 2 : 5;
    const digits = Math.min(
      7,
      Math.max(precision, Math.ceil(-Math.log10((high - low || 1) / 4))),
    );
    for (let i = 0; i <= (max === min ? 0 : 4); i++) {
      const v = log ? Math.expm1((i * span) / 4) * 0.001 : min + (i * span) / 4;
      parts.push(
        `<line x1="${L}" x2="${R}" y1="${y(v)}" y2="${y(v)}"/><text text-anchor="end" x="${L - 6}" y="${y(v) + 4}">${v.toFixed(digits)}</text>`,
      );
    }
    for (let i = 0; i <= ticks; i++) {
      const t = from + (i * this.span) / ticks;
      const time = new Date(t).toLocaleString(
        undefined,
        this.span > 86400000
          ? { month: "short", day: "numeric" }
          : {
              hour: "numeric",
              minute: "2-digit",
              second: this.span === 60000 ? "2-digit" : undefined,
            },
      );
      parts.push(
        `<text x="${x(t)}" y="250" text-anchor="${i === ticks ? "end" : i ? "middle" : "start"}">${time}</text>`,
      );
    }
    const info = new Map<number, string[]>();
    const add = (t: number, value: string) => {
      if (t >= from) info.set(t, [...(info.get(t) ?? []), value]);
    };
    for (const line of this.lines) {
      const rms = line.field === "rms_g";
      const name = rms
        ? "RMS"
        : line.field === "peak_g"
          ? "Peak"
          : this.selected[1].split(" (")[0];
      let path = "";
      for (const b of line.values) {
        if (b.low == null || b.high == null) continue;
        const a = b.low_at ?? b.end,
          z = b.high_at ?? b.end;
        add(a, name + " " + b.low + " " + unit);
        if (z !== a) add(z, name + " " + b.high + " " + unit);
        // Each sample or range stands alone. Never join neighboring buckets.
        if (a >= from) path += `M${x(a)} ${y(b.low)}v0.25`;
        if (z !== a && z >= from) path += `M${x(z)} ${y(b.high)}v0.25`;
      }
      parts.push(
        `<path class="${rms ? "rms" : "peak"}" stroke-width="2.6" stroke-linecap="round" d="${path}"/>`,
      );
    }
    if (event)
      for (const b of primary) {
        if (b.impact_at != null) {
          const t = b.impact_at;
          add(t, count(b.impacts, "impact") + " observed in bucket");
          parts.push(`<circle cx="${x(t)}" cy="7" r="3.5"/>`);
        }
        if (b.vibration_at != null) {
          const t = b.vibration_at;
          add(
            t,
            count(b.vibrations, "vibration start") + " observed in bucket",
          );
          parts.push(`<path class="vibration" d="M${x(t)} 12l5 9h-10Z"/>`);
        }
      }
    const desc =
      this.node.value +
      " · " +
      low.toFixed(precision) +
      " to " +
      high.toFixed(precision) +
      " " +
      unit;
    this.plot.innerHTML = `<svg role="img" aria-label="${desc}" viewBox="0 0 ${W} ${H}">${parts.join("")}<line class="cursor" y1="0" y2="224" visibility="hidden"/></svg>`;
    const legends =
      this.lines.length === 2
        ? '<b class="peakLabel">Peak</b> · <b class="rmsLabel">RMS</b> · '
        : "";
    this.status.innerHTML =
      legends +
      desc +
      (event
        ? ' · <span class="impactLabel">● Impact</span> · <span class="vibrationLabel">▲ Vibration start</span> · ' +
          totals
        : "") +
      (log ? " · Log scale, 0.001 g offset" : "") +
      (primary.some((b) => b.suspect)
        ? " · Includes receipt-time estimates"
        : "");
    const times = [...info.keys()].sort((a, b) => a - b);
    const display = (at: number) => {
      this.cursor = at;
      const cursor = this.plot.querySelector(".cursor")!;
      cursor.setAttribute("visibility", "visible");
      cursor.setAttribute("x1", String(x(at)));
      cursor.setAttribute("x2", String(x(at)));
      this.inspect.textContent = exact(at) + " · " + info.get(at)!.join(" · ");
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
