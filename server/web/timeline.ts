import { el, escapeText as esc, get, paint } from "./ui";
import { axis, siteClock } from "./time";
import {
  transition,
  levels,
  pct,
  explain,
  qualityLabel,
  stateName,
  type Transition,
  type Profile,
} from "./decision";

type EventMark = {
  id: number;
  at: number;
  previous_state: string;
  state: string;
  rule: string;
};
type Sample = [number, number | null, number, number, string, string, number];
type Response = {
  site: string;
  from: number;
  to: number;
  interval_ms: number;
  samples: Sample[];
  policies: string[];
  transitions: EventMark[];
  truncated: boolean;
};
type Point = {
  at: number;
  value: number | null;
  coverage: number;
  kind: string;
  quality: string;
  policy: string;
};
type History = {
  site: string;
  events: Transition[];
  policies: Record<string, { warning: Profile }>;
  next_before: number | null;
};
const range = el("siteRange") as HTMLSelectElement;
const plot = el("sitePlot"),
  inspect = el("siteInspect");
const older = el("older") as HTMLButtonElement,
  newer = el("newer") as HTMLButtonElement;
const key = "slopewatch.siteRange";
const stateClass = (v: string) => (levels.includes(v) ? v : "UNASSESSED");
export class Timeline {
  private site = "";
  private clock = siteClock();
  private now = 0;
  private next = 0;
  private selected = 0;
  private points: Point[] = [];
  private marks: EventMark[] = [];
  private from = 0;
  private to = 0;
  private interval = 0;
  private truncated = false;
  private controller?: AbortController;
  private page?: AbortController;
  private lastID?: number;
  private loadedID?: number;
  private latest = true;
  private before?: number;
  private retries = 0;
  private get span() {
    return Number(range.value) * 60000;
  }
  constructor() {
    try {
      const span = localStorage.getItem(key);
      if (span && Array.from(range.options).some((o) => o.value === span))
        range.value = span;
    } catch {}
    range.onchange = () => {
      try {
        localStorage.setItem(key, range.value);
      } catch {}
      this.reset();
      void this.load();
    };
    older.onclick = () => void this.events(this.before);
    newer.onclick = () => void this.events();
    el("decision").addEventListener("click", async (e) => {
      if (!(e.target instanceof Element) || !e.target.closest(".entry")) return;
      const site = this.site;
      if (!this.latest && !this.page) await this.events();
      if (this.site !== site) return;
      const row = el("transitions").querySelector<HTMLDetailsElement>(
        `[data-key="event-${this.lastID}"]`,
      );
      if (row) {
        row.open = true;
        row.querySelector("summary")?.focus();
      } else el("eventMessage").scrollIntoView({ block: "center" });
    });
    new ResizeObserver(() => this.draw()).observe(plot);
  }
  private reset() {
    this.controller?.abort();
    this.controller = undefined;
    this.from = this.to = this.next = this.selected = 0;
    this.points = [];
    this.marks = [];
    this.truncated = false;
    plot.replaceChildren();
    plot.onkeydown = plot.onpointerdown = plot.onpointermove = null;
    inspect.textContent = "";
    el("plotMessage").textContent = "Loading history…";
    el("traceLegend").replaceChildren();
  }
  update(site: string, timezone: string | undefined, now: number, id?: number) {
    this.now = now;
    if (
      this.site !== site ||
      (timezone && this.clock.zone !== siteClock(timezone).zone)
    ) {
      this.site = site;
      this.clock = siteClock(timezone);
      this.reset();
      this.page?.abort();
      this.page = undefined;
      this.latest = true;
      this.before = undefined;
      this.loadedID = undefined;
      this.retries = 0;
      older.hidden = newer.hidden = true;
      paint(el("transitions"), "");
      el("eventMessage").textContent = "Loading transitions…";
    }
    if (!site || !now || document.hidden) return;
    this.lastID = id ?? 0;
    if (!this.controller && (now >= this.next || now < this.to))
      void this.load();
    if (
      !this.page &&
      this.latest &&
      this.loadedID !== this.lastID &&
      now >= this.retries
    )
      void this.events();
  }
  private async events(before?: number) {
    if (this.page) return;
    const controller = (this.page = new AbortController());
    const requested = this.lastID,
      message = el("eventMessage");
    older.disabled = newer.disabled = true;
    try {
      const data = await get<History>(
        "warnings/history?site=" +
          encodeURIComponent(this.site) +
          "&limit=12" +
          (before ? "&before=" + before : ""),
        8000,
        controller.signal,
      );
      if (controller.signal.aborted || data.site !== this.site) return;
      const html = data.events
        .map((e) =>
          transition(e, data.policies[e.policy_digest]?.warning, this.clock),
        )
        .join("");
      paint(
        el("transitions"),
        html || "No confirmed transitions recorded for this site.",
      );
      this.latest = !before;
      this.loadedID = requested;
      if (
        data.events.some((e) =>
          ["pending", "sending", "retrying"].includes(
            e.notification?.status ?? "",
          ),
        )
      ) {
        this.loadedID = undefined;
        this.retries = this.now + 5000;
      }
      this.before = data.next_before ?? undefined;
      older.hidden = !this.before;
      newer.hidden = this.latest;
      message.textContent = before ? "Showing earlier transitions." : "";
    } catch {
      if (!controller.signal.aborted) {
        message.textContent =
          "Could not refresh transitions. Existing decisions may be outdated.";
        this.retries = this.now + 10000;
      }
    } finally {
      if (this.page === controller) {
        this.page = undefined;
        older.disabled = newer.disabled = false;
      }
    }
  }
  private async load() {
    const end = this.now,
      start = end - this.span;
    if (!this.site || !end) return;
    const controller = (this.controller = new AbortController());
    // Refresh only the tail of longer ranges. Overlap permits delayed commits.
    const from =
      this.to && this.to < end && !this.truncated
        ? Math.max(start, this.to - 15000)
        : start;
    this.next = end + 5000;
    try {
      const data = await get<Response>(
        "warnings/timeline?" +
          new URLSearchParams({
            site: this.site,
            from: String(from),
            to: String(end),
          }),
        10000,
        controller.signal,
      );
      if (controller.signal.aborted || data.site !== this.site) return;
      this.points = this.points.filter((p) => p.at >= start && p.at < from);
      for (const [
        at,
        sai,
        observed,
        coverage,
        quality,
        assessment,
        policy,
      ] of data.samples) {
        this.points.push({
          at,
          value: sai ?? (coverage > 0 ? observed : null),
          kind: sai != null ? "SAI" : "Observed",
          coverage,
          quality:
            qualityLabel(quality) +
            (assessment === "available" ? "" : " · Assessment " + assessment),
          policy: data.policies[policy],
        });
      }
      const events = new Map(this.marks.map((m) => [m.id, m]));
      for (const m of data.transitions) events.set(m.id, m);
      const sorted = [...events.values()]
        .filter((m) => m.at <= end)
        .sort((a, b) => a.at - b.at || a.id - b.id);
      const first = sorted.findIndex((m) => m.at >= start);
      this.marks = sorted.slice(first < 0 ? -1 : Math.max(0, first - 1));
      this.truncated = data.truncated || this.marks.length > 2048;
      this.marks = this.marks.slice(0, 2048);
      this.interval = data.interval_ms;
      this.from = start;
      this.to = end;
      el("plotMessage").textContent = this.truncated
        ? "Transition limit reached. Select a shorter range."
        : !this.points.length
          ? "No assessment samples in this range. Node readings may still be available."
          : !this.points.some((p) => p.value != null)
            ? "No eligible scores recorded in this range."
            : "";
      this.draw();
    } catch {
      if (!controller.signal.aborted)
        el("plotMessage").textContent =
          "History unavailable. Any displayed chart is outdated.";
    } finally {
      if (this.controller === controller) this.controller = undefined;
    }
  }
  private draw() {
    const width = plot.clientWidth;
    if (!this.to || !width) return;
    const L = 36,
      R = width - 8,
      from = this.from,
      to = this.to;
    const x = (t: number) => L + ((R - L) * (t - from)) / (to - from),
      y = (n: number) => 170 - 1.58 * n;
    const svg: string[] = [];
    const events = this.marks.filter((m) => m.at >= from);
    const seen = new Set<string>();
    for (let i = 0; i < this.marks.length; i++) {
      const m = this.marks[i],
        left = x(Math.max(from, m.at));
      const right = x(this.marks[i + 1]?.at ?? (this.truncated ? m.at : to));
      seen.add(m.state);
      const label = esc(m.state);
      svg.push(
        `<rect class="strip ${stateClass(m.state)}" x="${left}" width="${Math.max(0, right - left)}" y="184" height="22"><title>${label}</title></rect>`,
      );
      if (right - left > m.state.length * 9 + 8)
        svg.push(
          `<text class="bandLabel ${stateClass(m.state)}" x="${(left + right) / 2}" y="199" text-anchor="middle">${label}</text>`,
        );
      if (m.at >= from)
        svg.push(
          `<line class="marker" x1="${left}" x2="${left}" y1="12" y2="206"/><circle class="mark ${stateClass(m.state)}" cx="${left}" cy="184" r="4"/>`,
        );
    }
    for (const n of [0, 25, 50, 75, 100])
      svg.push(
        `<line x1="${L}" x2="${R}" y1="${y(n)}" y2="${y(n)}"/><text x="${L - 6}" y="${y(n) + 4}" text-anchor="end">${n}</text>`,
      );
    const fmt = axis(from, to, this.clock.zone),
      ticks = width < 480 ? 1 : width < 730 ? 3 : 5;
    for (let i = 0; i <= ticks; i++) {
      const t = from + ((to - from) * i) / ticks;
      svg.push(
        `<text x="${x(t)}" y="227" text-anchor="${i === 0 ? "start" : i === ticks ? "end" : "middle"}">${esc(fmt.format(t))}</text>`,
      );
    }
    const paths: Record<string, string[]> = { SAI: [], Observed: [] };
    let prev: Point | undefined;
    for (const p of this.points) {
      if (p.value != null) {
        const connected =
          prev?.value != null &&
          prev.kind === p.kind &&
          prev.policy === p.policy &&
          Math.floor(p.at / this.interval) ===
            Math.floor(prev.at / this.interval) + 1;
        paths[p.kind].push(
          (connected ? "L" : "M") +
            x(p.at).toFixed(2) +
            " " +
            y(p.value).toFixed(2) +
            (connected ? "" : "h0.2"),
        );
      }
      prev = p;
    }
    for (const [kind, d] of Object.entries(paths))
      if (d.length)
        svg.push(
          `<path class="${kind}" fill="none" stroke-width="2.5" stroke-linecap="round" d="${d.join("")}"/>`,
        );
    plot.innerHTML = `<svg viewBox="0 0 ${width} 234" aria-hidden="true">${svg.join("")}<line class="cursor" visibility="hidden" y1="12" y2="208"/></svg>`;
    el("traceLegend").innerHTML =
      `<b class="ok">━ Slope Anomaly Index (SAI)</b> · <b class="partialKey">┄ Partial score</b> · ${esc(this.clock.zone)}<small>Sampled every ${this.interval / 1000} s · ${seen.size ? "Confirmed states " + [...seen].map((s) => `<b class="${stateClass(s)}">${esc(s)}</b>`).join(" · ") + " · Dots mark transitions" : "No confirmed state in this range"}</small>`;
    const times = [
      ...new Set([...this.points.map((p) => p.at), ...events.map((m) => m.at)]),
    ].sort((a, b) => a - b);
    const cursor = plot.querySelector(".cursor")!;
    const show = (t: number, mark?: EventMark) => {
      this.selected = t;
      const p = this.points.find((p) => p.at === t);
      const state = this.marks.filter((m) => m.at <= t).pop();
      const event = mark ?? (state?.at === t ? state : undefined);
      const active =
        this.truncated && t > this.marks[this.marks.length - 1]?.at
          ? undefined
          : state?.state;
      const value =
        p?.value != null
          ? `${p.kind === "Observed" ? "Partial score" : "SAI"} ${p.value.toFixed(1)}${p.kind === "Observed" ? " points" : ""} · ${pct(p.coverage)} of scoring inputs by weight · ${p.quality}`
          : p
            ? "Score unavailable"
            : event
              ? ""
              : "No recorded sample";
      inspect.textContent = [
        this.clock.stamp(t),
        event
          ? `#${event.id} · ${stateName(event.previous_state)} → ${event.state} · ${explain(event.rule)}`
          : (active ?? "No confirmed state recorded"),
        value,
      ]
        .filter(Boolean)
        .join(" · ");
      inspect.title = p?.policy ?? "";
      cursor.setAttribute("visibility", "visible");
      for (const a of ["x1", "x2"]) cursor.setAttribute(a, String(x(t)));
    };
    if (this.selected >= from && this.selected <= to) show(this.selected);
    else
      inspect.textContent =
        "Tap, hover or use arrow keys to inspect recorded values.";
    plot.onpointermove = plot.onpointerdown = (e) => {
      const bounds = plot.getBoundingClientRect(),
        pos = e.clientX - bounds.left;
      const mark = events.find((m) => Math.abs(x(m.at) - pos) < 5);
      if (mark) {
        show(mark.at, mark);
        return;
      }
      const t = Math.round(
        from + (to - from) * Math.max(0, Math.min(1, (pos - L) / (R - L))),
      );
      let closest = this.points[0];
      for (const p of this.points)
        if (Math.abs(p.at - t) < Math.abs(closest.at - t)) closest = p;
      show(
        closest && Math.abs(closest.at - t) <= this.interval ? closest.at : t,
      );
    };
    plot.onkeydown = (e) => {
      if (
        !times.length ||
        !["ArrowRight", "ArrowLeft", "Home", "End"].includes(e.key)
      )
        return;
      e.preventDefault();
      const i = times.findIndex((t) => t >= this.selected);
      const at =
        e.key === "Home"
          ? 0
          : e.key === "End"
            ? times.length - 1
            : e.key === "ArrowLeft"
              ? this.selected < from
                ? times.length - 1
                : i - 1
              : i + (times[i] === this.selected ? 1 : 0);
      show(times[Math.max(0, Math.min(times.length - 1, at))]);
    };
  }
}
