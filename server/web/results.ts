import { el, escapeText as esc, fixed, table } from "./ui";
import { siteClock, axis } from "./time";
import type { Detail, Run } from "./recorder";

type NumberOrNull = number | null;
type Row = {
  reference_provenance?: string;
  observation?: { interrupted: boolean; derivations_withheld?: boolean };
  node: string;
  field: string;
  unit: string;
  basis: string;
  step?: number;
  count: number;
  reference: NumberOrNull;
  reference_unit?: string;
  mean: NumberOrNull;
  median: NumberOrNull;
  min: NumberOrNull;
  max: NumberOrNull;
  sd: NumberOrNull;
  range: NumberOrNull;
  mad: NumberOrNull;
  p05: NumberOrNull;
  p95: NumberOrNull;
  bias: NumberOrNull;
  mae: NumberOrNull;
  rmse: NumberOrNull;
  max_abs_error: NumberOrNull;
  coverage_pct: NumberOrNull;
  excluded?: Record<string, number>;
  reason?: string;
};
type Stream = {
  node: string;
  stream: string;
  period_ms: number;
  valid: number;
  count: number;
  expected_estimate: number;
  distinct_estimate: number;
  missing_estimate: NumberOrNull;
  median_ms: NumberOrNull;
  p95_ms: NumberOrNull;
  max_ms: NumberOrNull;
  max_gap_ms: number;
  coverage_pct: NumberOrNull;
  delayed: NumberOrNull;
  received_after_end: number;
  status: string;
  excluded: Record<string, number>;
  phases?: Record<string, number>;
};
type Point = { at: number; value: number; break?: boolean };
type Trace = { node: string; field: string; unit: string; points: Point[] };
type Trial = {
  label: string;
  at: number;
  until: number;
  restored_at: NumberOrNull;
  state_before: string;
  state_during: string;
  state_after: string;
  transition_ms: NumberOrNull;
  assessment_recovery_ms: NumberOrNull;
  degraded_ms: NumberOrNull;
  max_sai: NumberOrNull;
  samples: number;
  escalations: number;
  recoveries: number;
  note: string;
  matches:
    | {
        node: string;
        stream: string;
        valid: number;
        impacts: NumberOrNull;
        starts: NumberOrNull;
        peak_g: NumberOrNull;
        mean_rms_g: NumberOrNull;
        max_deg: NumberOrNull;
        response_ms: NumberOrNull;
        return_ms: NumberOrNull;
        stale_ms: NumberOrNull;
        estimated_missing: NumberOrNull;
        count: number;
        distinct_estimate: number;
        usable_after_restore: NumberOrNull;
        excluded: Record<string, number>;
        delayed: NumberOrNull;
        received_after_restore: number;
        last_before_at: NumberOrNull;
        first_after_at: NumberOrNull;
        note: string;
      }[]
    | null;
};
type ReportTable = { title: string; headers: string[]; rows: string[][] };
type Analysis = {
  dataset_id: string;
  presentation: {
    warning_summary: string;
    objective: string;
    timezone: string;
    conditions?: string[];
    actions: string[];
    notes?: string[];
    primary: ReportTable[] | null;
    response?: ReportTable[];
    detail?: ReportTable[];
  };
  analysis_version: string;
  generated_at: string;
  data_cutoff: string;
  availability: string;
  observation_count: number;
  experiment: Run;
  events: Detail["events"];
  results: Row[] | null;
  streams: Stream[];
  indicators:
    | {
        node: string;
        step?: number;
        name: string;
        unit: string;
        value: NumberOrNull;
        note?: string;
      }[]
    | null;
  charts: Trace[] | null;
  trials: Trial[] | null;
  intervals:
    | { node: string; kind: string; from: number; to: number; detail: string }[]
    | null;
  warnings: {
    initial: string;
    highest: string;
    transitions: number;
    state_ms: Record<string, number>;
    quality_ms: Record<string, number>;
    decisions:
      | {
          at: number;
          kind: string;
          previous_state: string;
          state: string;
          candidate?: { rule: string };
          confirmation_ms: NumberOrNull;
          reasons: string[] | null;
          contributions?: Record<string, number>;
        }[]
      | null;
    samples:
      | {
          at: number;
          sai: NumberOrNull;
          observed: number;
          weight: number;
          quality: string;
        }[]
      | null;
  };
  limitations: string[];
  methods: string[];
  outcome: string;
};
const num = (n: NumberOrNull, d = 3) => (n == null ? "—" : fixed(n, d));
const sec = (ms: NumberOrNull) => (ms == null ? "—" : num(ms / 1000) + " s");
const pairs = (values?: Record<string, number>, scale = 1, suffix = "") =>
  Object.entries(values ?? {})
    .map(([k, v]) => esc(k) + " " + Number(fixed(v / scale, 3)) + suffix)
    .join(" · ");
const small = (s: string) => (s ? "<small>" + s + "</small>" : "");
const fold = (title: string, body: string) =>
  body ? `<details><summary>${title}</summary>${body}</details>` : "";
const main = el("expResults");
let current: number | undefined, controller: AbortController | undefined;
export function showResults(id?: number) {
  if (current === id) return;
  current = id;
  controller?.abort();
  main.replaceChildren();
  if (id) void load(id);
}
async function load(id: number) {
  const request = new AbortController();
  controller = request;
  const url = "/api/v1/experiments/" + id + "/analysis";
  main.innerHTML =
    '<div class="expTitle"><h2>Results</h2><button type="button">Cancel</button></div><p role="status">Analyzing recorded measurements…</p>';
  main.querySelector("button")!.onclick = () => request.abort();
  try {
    const result = await fetch(
      url + "?timezone=" + encodeURIComponent(siteClock().zone),
      { signal: request.signal },
    );
    if (!result.ok)
      throw Error(
        [422, 429, 503].includes(result.status)
          ? await result.text()
          : "Results unavailable.",
      );
    const a: Analysis = await result.json();
    if (controller !== request || current !== id) return;
    main.innerHTML = render(a, url);
    setupPlot(a);
  } catch (err) {
    if (controller !== request || current !== id) return;
    main.innerHTML = `<h2>Results</h2><p role="status">${request.signal.aborted ? "Analysis cancelled." : esc(err instanceof Error ? err.message : "Unable to load results.")}</p><button type="button">Retry analysis</button>`;
  }
  main.querySelector("button")!.onclick = () => void load(id);
}
function render(a: Analysis, url: string) {
  const run = a.experiment,
    clock = siteClock(a.presentation.timezone),
    w = a.warnings,
    rows = a.results ?? [];
  const stamp = (t: number) => esc(clock.stamp(t));
  const groups = rows.filter(
    (r) => r.basis === "equal steps" || r.basis === "samples",
  );
  const view = a.presentation;
  const renderTables = (tables?: ReportTable[] | null) =>
    (tables ?? [])
      .map(
        (t) =>
          "<h3>" +
          esc(t.title) +
          "</h3>" +
          table(
            t.headers.map(esc),
            t.rows.map((r) => r.map(esc)),
            "",
          ),
      )
      .join("");
  const query = new URLSearchParams({
    cutoff: a.data_cutoff,
    dataset: a.dataset_id,
    timezone: clock.zone,
  }).toString();
  const label = (r: Row) =>
    esc(r.node || "Site") +
    small(
      (r.step ? "Step " + r.step + " · " : "") +
        esc(r.field) +
        " (" +
        esc(r.unit) +
        ")" +
        (r.basis === "repeat means" ? " · repeats" : ""),
    );
  const detailed = table(
    [
      "Measurement",
      "Min",
      "Median",
      "Max",
      "Range",
      "P05 / P95",
      "MAD",
      "Exclusions",
    ],
    rows
      .filter((r) => !groups.includes(r))
      .map((r) => [
        label(r) +
          small(
            esc([r.basis, r.reference_provenance].filter(Boolean).join(" · ")),
          ),
        num(r.min),
        num(r.median),
        num(r.max),
        num(r.range),
        num(r.p05) + " / " + num(r.p95),
        num(r.mad),
        pairs(r.excluded) || "—",
      ]),
    "",
  );
  const delivery = table(
    [
      "Stream",
      "Usable / distinct ≈ / stored",
      "Expected ≈",
      "Usable time",
      "Delay · median / P95 / max (ms)",
      "Longest gap",
      "Late",
    ],
    a.streams.map((s) => [
      esc(s.node) +
        " · " +
        s.stream +
        small("Every " + s.period_ms / 1000 + " s"),
      s.valid +
        " / " +
        s.distinct_estimate +
        " / " +
        s.count +
        small(esc(s.status)) +
        small(pairs(s.excluded)) +
        small(pairs(s.phases)),
      String(s.expected_estimate) +
        small(
          s.missing_estimate != null
            ? s.missing_estimate + " estimated missing"
            : "",
        ),
      s.coverage_pct == null ? "—" : num(s.coverage_pct, 1) + "%",
      [s.median_ms, s.p95_ms, s.max_ms].map((x) => num(x, 1)).join(" / "),
      s.count ? sec(s.max_gap_ms) : "—",
      (s.delayed ?? "—") + small(s.received_after_end + " after end"),
    ]),
    "",
  );
  const trial = (a.trials ?? [])
    .map((t) => {
      const fault = run.template === "EXP-07";
      const ts = (v: NumberOrNull) => (v == null ? "—" : stamp(v));
      const matches = table(
        fault
          ? [
              "Node",
              "Last before",
              "Stale estimate",
              "First new usable after restore",
              "Delayed",
              "After restore · usable / stored",
              "Missing estimate",
            ]
          : [
              "Node",
              "Impacts / starts",
              "Peak / RMS (g)",
              "Max tilt °",
              "Response",
              "Return",
            ],
        (t.matches ?? []).map((m) => [
          esc(m.node) +
            " · " +
            m.stream +
            small(m.valid + " usable") +
            (fault
              ? small(
                  m.distinct_estimate + " distinct ≈ / " + m.count + " stored",
                ) + small(pairs(m.excluded))
              : "") +
            small(esc(m.note)),
          ...(fault
            ? [
                ts(m.last_before_at),
                sec(m.stale_ms),
                ts(m.first_after_at),
                String(m.delayed ?? "—"),
                t.restored_at != null
                  ? m.usable_after_restore + " / " + m.received_after_restore
                  : "—",
                String(m.estimated_missing ?? "—"),
              ]
            : [
                m.impacts != null ? m.impacts + " / " + m.starts : "—",
                num(m.peak_g) + " / " + num(m.mean_rms_g),
                num(m.max_deg),
                sec(m.response_ms),
                sec(m.return_ms),
              ]),
        ]),
        "No matching observations.",
      );
      return fold(
        esc(t.label) +
          " · " +
          esc(clock.time(t.at)) +
          " · " +
          sec(t.until - t.at),
        `<p>${esc(t.note)} ${esc(t.state_before)} → ${esc(t.state_during)} ${t.state_after ? " → " + esc(t.state_after) : ""} · ${t.escalations} escalations · ${t.recoveries} recoveries · ${t.samples} assessment samples · peak SAI ${num(t.max_sai)}</p><p>First transition ${sec(t.transition_ms)}${fault ? " · first impaired assessment " + sec(t.degraded_ms) + " · good assessment after restore " + sec(t.assessment_recovery_ms) : ""}</p>${matches}`,
      );
    })
    .join("");
  const timeline = [
    ...a.events.map((e, i) => ({
      at: e.at,
      kind: "Operator",
      label: view.actions[i],
    })),
    ...(w.decisions ?? []).map((d) => ({
      at: d.at,
      kind: d.kind === "reset" ? "Administrative reset" : d.kind,
      label: [
        d.previous_state + " → " + d.state,
        d.candidate?.rule,
        d.confirmation_ms != null
          ? "confirmation " + sec(d.confirmation_ms)
          : "",
        d.kind === "reset" ? "" : d.reasons?.join(", "),
        pairs(d.contributions),
      ]
        .filter(Boolean)
        .join(" · "),
    })),
    ...(a.intervals ?? []).map((g) => ({
      at: g.from,
      kind: g.kind,
      label: g.node + " " + g.detail + " · " + sec(g.to - g.from),
    })),
  ].sort((a, b) => a.at - b.at);
  let i = 0;
  const samples = w.samples ?? [];
  const timeTable = table(
    [
      "Time",
      "Event",
      "Detail",
      ...(samples.length ? ["Next assessment ≤5 s"] : []),
    ],
    timeline.map((e) => {
      while (i < samples.length && samples[i].at < e.at) i++;
      const p = samples[i];
      return [
        stamp(e.at),
        esc(e.kind),
        esc(e.label),
        ...(samples.length
          ? [
              p && p.at - e.at <= 5000
                ? (p.sai != null
                    ? "SAI " + num(p.sai, 1)
                    : "Observed " + num(p.observed, 1)) +
                  " · " +
                  num(p.weight * 100, 1) +
                  "% weight" +
                  small(esc(p.quality))
                : "—",
            ]
          : []),
      ];
    }),
    "",
  );
  const files = [
    ["results.csv", "Results CSV"],
    ["observations.csv", "Observations CSV"],
    ["analysis.json", "JSON"],
    ["report.md", "Markdown report"],
  ];
  return `<div class="expTitle"><h2>Results</h2><button type="button">Recalculate</button></div>
 <p role="status">${esc(a.availability)}</p>
 <p>${esc(view.objective)}</p>
 ${renderTables(view.primary) || "<p>Insufficient observations for this procedure.</p>"}
 ${(view.notes ?? []).map((note) => "<small>" + esc(note) + "</small>").join("")}
 ${a.charts?.length ? '<div id="resultPlot"></div>' : ""}
 ${renderTables(view.response)}
 <div class="expButtons">${files.map(([v, l]) => `<a href="${url}?format=${v}&amp;${esc(query)}" download>${l}</a>`).join("")}</div>
 <small>${a.observation_count} stored records · ${esc(clock.zone)} · cutoff ${stamp(Date.parse(a.data_cutoff))}</small>
 ${a.limitations
   .filter((s) =>
     /Incomplete|Interrupted|change|expire|No assessment|Configured or supported|No eligible|No .*measurements|exceeded/.test(
       s,
     ),
   )
   .map((s) => `<p class="warn">${esc(s)}</p>`)
   .join("")}
 ${trial ? fold("Action windows", trial) : ""}
 ${fold("Observation intervals and additional statistics", renderTables(view.detail?.filter((t) => t.title !== "Site assessment")))}
 ${fold("Site assessment and warnings", `<p>${esc(view.warning_summary)}<br>${pairs(w.state_ms, 1000, " s")}</p><small>Assessment quality · ${pairs(w.quality_ms, 1000, " s")}</small>` + renderTables(view.detail?.filter((t) => t.title === "Site assessment")))}
 ${fold("Actions, warning decisions and gaps", timeTable)}
 ${fold("Delivery and completeness", delivery)}
 ${fold("Distribution and exclusions", detailed)}
 ${fold("Methods and limitations", `<p>Generated ${stamp(Date.parse(a.generated_at))}. Analysis ${esc(a.analysis_version)} · Data ID ${esc(a.dataset_id)}. Downloads use this cutoff. Recalculate to include late arrivals.</p>${[...a.methods, ...a.limitations, a.outcome].map((s) => "<p>" + esc(s) + "</p>").join("")}`)}
 `;
}

type Plot = {
  label: string;
  lines: Trace[];
  horizontal?: string;
  reference?: boolean;
};
function setupPlot(a: Analysis) {
  if (!a.charts?.length) return;
  const run = a.experiment,
    box = el("resultPlot"),
    clock = siteClock(a.presentation.timezone);
  const plots: Plot[] = [];
  const add = (label: string, fields: string[], reference = false) => {
    const lines = a.charts!.filter((l) => fields.includes(l.field));
    if (lines.length) plots.push({ label, lines, reference });
  };
  const scatter = (
    label: string,
    field: string,
    result: "bias" | "mean",
    horizontal: string,
  ) => {
    const lines: Trace[] = [];
    for (const node of run.nodes) {
      const points = (a.results ?? [])
        .filter(
          (r) =>
            r.node === node &&
            r.field === field &&
            r.basis === "step" &&
            !(
              field === "Soil filtered" &&
              (r.observation?.interrupted ||
                r.observation?.derivations_withheld)
            ) &&
            r.reference != null &&
            r[result] != null,
        )
        .map((r) => ({ at: r.reference!, value: r[result]!, break: true }));
      if (points.length)
        lines.push({
          node,
          field: label,
          unit: field === "Inclination" ? "deg" : "ADC",
          points,
        });
    }
    if (lines.length) plots.push({ label, lines, horizontal });
  };
  const sai = () =>
    add("Recorded assessment", ["Complete SAI", "Partial contribution"]);
  if (run.template === "EXP-06") sai();
  if (run.template === "EXP-07")
    add("Telemetry availability", ["MOT availability", "ENV availability"]);
  if (run.template === "EXP-03") add("Disturbances", ["Peak", "RMS"]);
  if (run.template === "EXP-05B") {
    add("Soil readings", ["Soil raw", "Soil filtered"]);
    scatter("Filtered ADC by water added", "Soil filtered", "mean", "mL");
  }
  if (run.template === "EXP-05A") add("Rain plate", ["Rain"]);
  add("Relative inclination", ["Inclination"], true);
  if (run.template === "EXP-02") {
    scatter("Mean inclination by reference", "Inclination", "mean", "deg");
    scatter("Signed error by reference", "Inclination", "bias", "deg");
  }
  if (run.template !== "EXP-03") add("Motion RMS", ["RMS"]);
  if (run.template !== "EXP-05B")
    add("Soil readings", ["Soil raw", "Soil filtered"]);
  if (run.template !== "EXP-05A") add("Rain plate", ["Rain"]);
  if (run.template !== "EXP-06") sai();
  if (!plots.length) return;
  box.innerHTML = `<div class="expTitle"><h3>Measurements</h3><select aria-label="Measurement chart">${plots.map((p) => "<option>" + esc(p.label) + "</option>").join("")}</select></div><div class="plot expPlot"></div>`;
  const select = box.querySelector("select")!,
    host = box.querySelector<HTMLElement>(".plot")!;
  const draw = () => {
    const { lines, reference, horizontal } = plots[select.selectedIndex];
    const availability = lines[0].unit === "valid";
    const width = Math.max(280, host.clientWidth),
      left = 54,
      right = width - 10;
    const refs = reference
      ? (run.steps ?? []).filter((s) => s.angle_deg != null && s.confirmed_at)
      : [];
    const markers = horizontal
      ? []
      : a.events.filter((e) =>
          [
            "marker",
            "disturbance_start",
            "disturbance_end",
            "confirm",
          ].includes(e.type),
        );
    const decisions = horizontal
      ? []
      : (a.warnings.decisions ?? []).filter(
          (d) => d.kind === "transition" || d.kind === "reset",
        );
    const times = new Set<number>([...markers, ...decisions].map((e) => e.at));
    const boundaries = new Map<number, string[]>();
    const record = (at: number, text: string) => {
      times.add(at);
      boundaries.set(at, [...(boundaries.get(at) ?? []), text]);
    };
    if (!horizontal)
      (run.steps ?? []).forEach((step, i) => {
        const label = a.presentation.conditions?.[i] ?? "Step " + (i + 1);
        if (
          step.confirmed_at &&
          step.observe_from &&
          step.observe_from > step.confirmed_at
        )
          record(step.confirmed_at, label + " · settling begins");
        if (step.observe_from && step.observe_until) {
          if (step.observe_from === step.observe_until)
            record(step.observe_from, label + " · no observation time");
          else {
            record(step.observe_from, label + " · observation begins");
            record(step.observe_until, label + " · observation ends");
          }
        }
      });

    let low = Infinity,
      high = -Infinity;
    for (const p of lines)
      for (const v of p.points) {
        times.add(v.at);
        low = Math.min(low, v.value);
        high = Math.max(high, v.value);
      }
    for (const s of refs) {
      low = Math.min(low, s.angle_deg!);
      high = Math.max(high, s.angle_deg!);
    }
    if (high === low) {
      high += 0.5;
      low -= 0.5;
    }
    const sorted = [...times].sort((x, y) => x - y),
      from = horizontal ? sorted[0] : run.started_at,
      to = horizontal ? sorted[sorted.length - 1] : run.ended_at!;
    const x = (at: number) =>
      left + (right - left) * (to === from ? 0.5 : (at - from) / (to - from));
    const y = (v: number) => 14 + 140 * ((high - v) / (high - low));
    const format = axis(from, to, clock.zone);
    const svg: string[] = [],
      legend: string[] = [];
    const shade = (lo: number, hi: number) =>
      svg.push(
        `<rect x="${x(lo)}" y="10" width="${Math.max(0, x(hi) - x(lo))}" height="148" fill="var(--warn)" opacity="0.1"/>`,
      );
    if (!horizontal) {
      for (const step of run.steps ?? []) {
        if (
          step.confirmed_at &&
          step.observe_from &&
          step.observe_from > step.confirmed_at
        )
          shade(step.confirmed_at, step.observe_from);
      }
      if (run.template === "EXP-07")
        for (const t of a.trials ?? []) shade(t.at, t.until);
      if (run.template === "EXP-06" || run.template === "EXP-07") {
        const states = [{ at: from, state: a.warnings.initial }, ...decisions];
        states.forEach((d, i) => {
          const end = states[i + 1]?.at ?? to;
          svg.push(
            `<rect class="${esc(d.state)}" x="${x(d.at)}" y="162" height="10" width="${x(end) - x(d.at)}" fill="currentColor"/>`,
          );
        });
        for (const state of new Set(states.map((s) => s.state)))
          legend.push(`<b class="${esc(state)}">${esc(state)}</b>`);
      }
    }
    for (let i = 0; i <= 4; i++) {
      if (availability && i !== 2) continue;
      const val = low + ((high - low) * i) / 4;
      svg.push(
        `<line x1="${left}" x2="${right}" y1="${y(val)}" y2="${y(val)}"/><text x="${left - 4}" y="${y(val) + 4}" text-anchor="end">${availability ? "Valid" : Number(fixed(val, 3))}</text>`,
      );
    }
    const ticks = width < 490 ? 1 : 4;
    for (let i = 0; i <= ticks; i++) {
      const at = from + ((to - from) * i) / ticks;
      if (i && from === to) break;
      svg.push(
        `<text x="${x(at)}" y="192" text-anchor="${i === 0 ? "start" : i === ticks ? "end" : "middle"}">${horizontal ? num(at, 2) : esc(format.format(at))}</text>`,
      );
    }
    if (!horizontal) {
      const actionTimes = new Set(markers.map((m) => m.at));
      for (const t of boundaries.keys())
        if (!actionTimes.has(t))
          svg.push(
            `<line x1="${x(t)}" x2="${x(t)}" y1="10" y2="158" stroke-dasharray="2 3"/>`,
          );
    }
    for (const at of new Set(markers.map((m) => m.at)))
      svg.push(
        `<path d="M${x(at)} 8v150" stroke="var(--muted)" stroke-dasharray="3 4" opacity=".65"/>`,
      );
    if (markers.length) legend.push("Dashed · actions");
    if (boundaries.size) legend.push("Dotted · observation limits");
    if (!horizontal && run.parameters.settle_s)
      legend.push("Shading · settling");
    if (refs.length)
      legend.push("Dashed · entered reference (see source by step)");
    for (const s of refs) {
      const v = y(s.angle_deg!);
      svg.push(
        `<path d="M${x(s.confirmed_at!)} ${v}H${x(s.observe_until ?? s.ended_at!)}" stroke="var(--ink)" stroke-width="2" stroke-dasharray="5 4"/>`,
      );
    }
    const inspection = new Map<number, string[]>();
    const remember = (at: number, detail: string) => {
      const d = inspection.get(at) ?? [];
      d.push(detail);
      inspection.set(at, d);
    };
    for (const m of markers)
      remember(m.at, a.presentation.actions[m.revision - 1] ?? m.type);
    for (const [at, labels] of boundaries)
      for (const text of labels) remember(at, text);
    for (const d of decisions)
      remember(d.at, d.previous_state + " → " + d.state);
    for (const [i, l] of lines.entries()) {
      const color = "series" + (l.node ? run.nodes.indexOf(l.node) % 4 : i % 4),
        dash =
          [
            "Soil raw",
            "Partial contribution",
            "RMS",
            "ENV availability",
          ].includes(l.field) &&
          lines.some((other) => other !== l && l.node === other.node);
      const label = horizontal
        ? l.node
        : (l.node ? l.node + " · " : "") + l.field;
      legend.push(`<b class="${color}">${dash ? "┄" : "━"} ${esc(label)}</b>`);
      const path: string[] = [];
      for (const p of l.points) {
        const px = x(p.at).toFixed(2),
          py = y(p.value).toFixed(2);
        if (horizontal)
          svg.push(
            `<circle class="${color}" cx="${px}" cy="${py}" r="${3 + 2 * (i % 4)}"/>`,
          );
        else
          path.push(
            (p.break ? "M" : "L") + px + " " + py + (p.break ? "h0.15" : ""),
          );
        remember(
          p.at,
          label +
            (availability
              ? " · valid observation"
              : " " + num(p.value) + " " + l.unit),
        );
      }
      if (!horizontal)
        svg.push(
          `<path class="${color}" fill="none" stroke-width="2" stroke-linecap="round" stroke-dasharray="${dash ? "4 3" : "none"}" d="${path.join("")}"/>`,
        );
    }
    host.innerHTML = `<div class="legend">${availability ? "Valid readings" : esc(lines[0].unit)} · ${horizontal ? "Reference (" + horizontal + ")" : esc(clock.zone)} · ${legend.join(" · ")}</div>
 <svg viewBox="0 0 ${width} 202" aria-hidden="true">${svg.join("")}<line class="cursor" y1="6" y2="173"/></svg>
 <input type="range" aria-label="Inspect measurements" min="0" max="${sorted.length - 1}" value="0"><output></output>`;
    const slider = host.querySelector("input")!,
      plot = host.querySelector("svg")!,
      cursor = plot.querySelector(".cursor")!;
    const show = (index: number) => {
      const at = sorted[index];
      slider.value = String(index);
      const label =
        (horizontal ? num(at) + " " + horizontal : clock.stamp(at)) +
        " · " +
        (inspection.get(at) ?? []).join(" · ");
      host.querySelector("output")!.textContent = label;
      slider.setAttribute("aria-valuetext", label);
      for (const key of ["x1", "x2"]) cursor.setAttribute(key, String(x(at)));
    };
    slider.oninput = () => show(Number(slider.value));
    const inspect = (e: PointerEvent) => {
      const rect = plot.getBoundingClientRect(),
        px = ((e.clientX - rect.left) * width) / rect.width;
      let best = 0;
      for (let i = 1; i < sorted.length; i++)
        if (Math.abs(x(sorted[i]) - px) < Math.abs(x(sorted[best]) - px))
          best = i;
      show(best);
    };
    plot.onpointerdown = plot.onpointermove = inspect;
    if (!horizontal && run.steps?.some((s) => s.confirmed_at)) {
      const jumps = document.createElement("div");
      jumps.className = "expButtons";
      run.steps.forEach((s, i) => {
        if (!s.confirmed_at) return;
        const b = document.createElement("button");
        b.type = "button";
        b.textContent = a.presentation.conditions?.[i] ?? "Step " + (i + 1);
        b.onclick = () => show(sorted.indexOf(s.confirmed_at!));
        jumps.append(b);
      });
      host.prepend(jumps);
    }
    show(0);
  };
  select.onchange = draw;
  draw();
}
