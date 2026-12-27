import { el, escapeText as esc, fixed, table } from "./ui";
import { duration } from "./diagnostics";
import { siteClock } from "./time";
import type { Site } from "./assessment";

type Target = {
  label: string;
  target?: number;
  unit?: string;
  suggested_s?: number;
};
export type Plan = {
  id: string;
  version: number;
  title: string;
  instruction: string;
  actions?: string[];
  steps?: Target[];
};
type Reference = {
  provenance?: string;
  applied_target?: boolean;
  value?: number;
  unit?: string;
  angle_deg?: number;
};
type Step = Reference & {
  started_at?: number;
  confirmed_at?: number;
  observe_from?: number;
  observe_until?: number;
  ended_at?: number;
  status?: string;
};
export type Summary = {
  id: number;
  name: string;
  site: string;
  template: string;
  started_at: number;
  ended_at?: number;
  status: string;
  revision: number;
};
export type Run = Summary & {
  plan: Plan;
  nodes: string[];
  notes?: string;
  current: number;
  steps?: Step[];
  disturbance?: { node?: string };
  parameters: {
    length_mm?: number;
    length_source?: string;
    depth_source?: string;
    soil_mass_source?: string;
    initial_moisture?: string;
    settle_s?: number;
    observe_s?: number;
    soil_mass_g?: number;
    depth_mm?: number;
    soil?: string;
  };
  context: {
    site_name: string;
    timezone?: string;
    warning_state: string;
    participants: { id: string; maintenance_id?: number }[];
  };
};
type Span = { first: number; last: number };
export type Detail = {
  experiment: Run;
  now: number;
  can_record: boolean;
  next_before?: number;
  events: (Reference & {
    at: number;
    revision: number;
    step?: number;
    type: string;
    label?: string;
    node?: string;
    notes?: string;
  })[];
  history: {
    policy_changed: boolean;
    retention_days: number;
    outside_retention: boolean;
    assessment_edge_gap: boolean;
    first_assessment?: number;
    last_assessment?: number;
    nodes: {
      node: string;
      MOT?: Span;
      ENV?: Span;
      maintenance_changed: boolean;
      baseline_changed: boolean;
      calibration_due: boolean;
    }[];
  };
};
const numeric = (name: string, label: string, attrs: string) =>
  `<label>${label}<input type="number" name="${name}" ${attrs}></label>`;
const source = (name: string, title: string) =>
  `<label>${title}<select name="${name}"><option value="">Unspecified</option><option value="measured">Measured</option><option value="estimated">Estimated</option><option value="unknown">Unknown</option><option value="not_applicable">Not applicable</option></select></label>`;
const notes = `<label>Notes <textarea name="notes" rows="2" maxlength="1000"></textarea></label>`;
const option = (s: string, label = s) =>
  `<option value="${esc(s)}">${esc(label)}</option>`;
const isBoard = (id: string) => id === "EXP-02" || id === "EXP-04";

export function startForm(plans: Plan[], site: Site) {
  return `<form id="expStart">
 <div class="expFields"><label>Template<select name="template">${plans.map((p) => option(p.id, p.id + " · " + p.title)).join("")}</select></label>
 <label>Experiment name<input name="name" maxlength="100" required></label></div>
 <div id="expParameters"></div>
 <fieldset><legend>Participating nodes</legend>${site.nodes.map((n) => `<label><input type="checkbox" name="nodes" value="${esc(n.id)}" checked>${esc(n.id)}</label>`).join("")}</fieldset>
 ${notes}<button class="primary">Start experiment</button></form>`;
}

export function configure(p: Plan) {
  const name =
    el("expStart").querySelector<HTMLInputElement>("input[name=name]")!;
  if (!name.value || name.value === name.dataset.previous)
    name.value = p.id === "CUSTOM" ? "" : p.title;
  name.dataset.previous = p.title;
  const fields: string[] = [];
  if (p.id === "EXP-01")
    fields.push(
      numeric(
        "minutes",
        "Duration (min)",
        'min="1" max="10080" value="30" required',
      ),
    );
  if (isBoard(p.id))
    fields.push(
      numeric(
        "length_mm",
        "Pivot distance (mm)",
        'min="0.001" max="100000" step="any" placeholder="Optional, e.g. 300"',
      ),
      source("length_source", "Distance source"),
      numeric(
        "height_uncertainty_mm",
        "Height uncertainty (± mm, optional)",
        'min="0.000001" step="any"',
      ),
    );
  if (["EXP-02", "EXP-05A", "EXP-05B"].includes(p.id)) {
    const environmental = p.id !== "EXP-02";
    const [settle, observe] =
      p.id === "EXP-05A" ? [15, 60] : p.id === "EXP-05B" ? [60, 120] : [10, 50];
    fields.push(
      numeric(
        "settle_s",
        "Settle (s)",
        `min="0" max="3600" value="${settle}" required`,
      ),
      numeric(
        "observe_s",
        "Observe (s)",
        `min="1" max="604800" value="${observe}" required`,
      ),
    );
    if (environmental)
      fields.push(
        "<small>Set settling to 0 to start immediately. These suggested times do not guarantee stability.</small>",
      );
  }
  if (p.id === "EXP-05B")
    fields.push(
      numeric(
        "soil_mass_g",
        "Initial soil mass (g)",
        'min="0.001" step="any" max="10000000"',
      ),
      source("soil_mass_source", "Mass source"),
      numeric(
        "depth_mm",
        "Insertion depth (mm)",
        'min="0" step="any" max="100000"',
      ),
      source("depth_source", "Depth source"),
      '<label>Initial moisture (optional)<input name="initial_moisture" maxlength="100" placeholder="Unknown or observed condition"></label>',
      '<label>Soil description<input name="soil" maxlength="240"></label>',
    );
  el("expParameters").innerHTML =
    `<p>${esc(p.instruction)}</p>${p.steps && p.steps.length > 1 ? `<small>Suggested sequence · ${p.steps.map(target).join(" → ")}</small>` : ""}<div class="expFields">${fields.join("")}</div>`;
}

const quantity = (value?: number, unit?: string) =>
  value == null
    ? "—"
    : unit === "deg"
      ? value + "°"
      : value + " " + (value === 1 && unit === "drops" ? "drop" : esc(unit));
function target(p: Target) {
  return p.target == null
    ? esc(p.label)
    : (p.unit === "drops" ? esc(p.label) + " · " : "") +
        quantity(p.target, p.unit);
}
function reference(r: Reference) {
  if (r.value == null)
    return r.provenance === "unknown"
      ? "Unknown"
      : r.provenance === "not_applicable"
        ? "Not applicable"
        : "—";
  return (
    quantity(r.value, r.unit) +
    (r.applied_target
      ? " as suggested"
      : " · " + esc(r.provenance || "source unspecified")) +
    (r.angle_deg != null && r.unit === "mm"
      ? " (" + fixed(r.angle_deg, 3) + "°)"
      : "")
  );
}
const button = (type: string, label: string, primary = false) =>
  `<button type="button" data-action="${type}" ${primary ? 'class="primary"' : ""}>${label}</button>`;

export function runHeader(r: Run) {
  const stamp = siteClock(r.context.timezone).stamp;
  const s = r.steps?.[r.current - 1],
    p = r.plan.steps?.[r.current - 1];
  let step = "";
  if (!r.ended_at && p && s) {
    const board = isBoard(r.template);
    const height =
      board && r.parameters.length_mm
        ? ` · ${fixed(r.parameters.length_mm! * Math.sin((p.target! * Math.PI) / 180))} mm at ${r.parameters.length_mm} mm`
        : "";
    step = `<div class="expStep"><strong>Step ${r.current} of ${r.steps!.length} · ${p.target == null ? "" : "Target "}${target(p)}${height}</strong>
 ${r.template === "EXP-04" ? `<small>Suggested time · ${(p.suggested_s ?? 0) / 60} min from start</small>` : ""}
 ${s.confirmed_at ? `<p>Confirmed ${s.value == null ? "action" + (s.provenance ? " · " + reference(s) : "") : reference(s)} · ${esc(stamp(s.confirmed_at))}</p>` : p.target != null ? `<p>${esc(p.label)}</p>` : ""}
 <div id="expPhase"></div></div>`;
  }
  return `<div class="expTitle"><h2>${esc(r.name)}</h2><b>${esc(r.status)} · <span id="expElapsed">${duration(((r.ended_at ?? r.started_at) - r.started_at) / 1000)}</span></b></div>
 <small>${esc(r.context.site_name)} · ${esc(r.template)} v${r.plan.version} · ${esc(stamp(r.started_at))}${r.ended_at ? " – " + esc(stamp(r.ended_at)) : ""}</small>
 ${r.ended_at ? "" : `<p>${esc(r.plan.instruction)}</p>${step}`}`;
}

export function tick(r: Run, now: number) {
  const elapsed = document.getElementById("expElapsed");
  if (!elapsed || r.ended_at) return;
  elapsed.textContent = duration(Math.max(0, now - r.started_at) / 1000);
  const s = r.steps?.[r.current - 1],
    phase = document.getElementById("expPhase");
  if (!phase || !s?.observe_from) return;
  const remaining = (end: number) =>
    duration(Math.ceil((end - now) / 1000)) + " remaining";
  const extend = document.querySelector<HTMLButtonElement>(
    "#expControls [data-action=extend]",
  );
  if (extend && s.observe_until)
    extend.disabled =
      now >= s.observe_until ||
      s.observe_until - s.observe_from + 60000 > 604800000;
  phase.textContent =
    now < s.observe_from
      ? "Settling · " + remaining(s.observe_from)
      : !s.observe_until
        ? "Observing · " + duration((now - s.observe_from) / 1000)
        : now < s.observe_until
          ? "Observing · " + remaining(s.observe_until)
          : "Observation ended. Waiting for you to continue.";
}

function stepForm(r: Run) {
  const s = r.steps?.[r.current - 1];
  if (!s) return "";
  if (s.observe_from)
    return (
      button(
        "advance",
        isBoard(r.template) ? "Leave position" : "Finish step",
        true,
      ) +
      (s.observe_until && ["EXP-05A", "EXP-05B"].includes(r.template)
        ? button("extend", "Extend by 60 s")
        : "") +
      "<small>This closes the observation, even if time remains.</small>"
    );
  const board = isBoard(r.template),
    drops = r.template === "EXP-05A";
  const suggested = drops ? r.plan.steps?.[r.current - 1].target : undefined;
  return `<form id="expConfirm" data-step="${r.current}">
 <div class="expFields">${numeric("value", board ? "Reference (optional)" : drops ? "Droplets (optional)" : "Cumulative water (mL)", 'min="0" ' + (drops ? 'step="1" max="100000"' : 'step="any"'))}
 ${board ? '<label>Reference unit<select name="unit"><option value="deg">Angle (°)</option><option value="mm" ' + (r.parameters.length_mm ? "" : "disabled") + ">Height (mm)</option></select></label>" : `<input type="hidden" name="unit" value="${drops ? "drops" : "mL"}">`}
 ${source("provenance", board ? "Reference source" : "Quantity source")}</div>
 <small>Leave the value blank for an unknown quantity.${board ? " Only independently measured references count as measured." : ""}</small>
 ${board && r.parameters.length_mm ? `<small>Measure vertically from horizontal, ${r.parameters.length_mm} mm along the board from its pivot.</small><output id="expGeometry"></output>` : ""}
 ${drops ? "<small>Leave the count blank to record the action only. Use the suggested quantity only if you applied it.</small>" : ""}
 <label>Step note (optional)<input name="notes" maxlength="1000"></label>
 <div class="expButtons"><button class="primary">${board ? "Confirm position" : "Confirm action"}</button>${suggested != null ? `<button name="applied" value="${suggested}">Applied ${quantity(suggested, "drops")}</button>` : ""}${button("skip", "Skip step")}</div></form>`;
}
export function geometry(r: Run) {
  const form = document.getElementById("expConfirm") as HTMLFormElement | null;
  const length = r.parameters.length_mm;
  if (!form || !length) return;
  const value = form.elements.namedItem("value") as HTMLInputElement;
  const height =
    form.querySelector<HTMLSelectElement>("select[name=unit]")!.value === "mm";
  value.max = String(height ? length : 90);
  const v = value.valueAsNumber;
  el("expGeometry").textContent = !value.value
    ? "Without a reference, only observed values are analyzed."
    : !value.validity.valid
      ? "Outside the board’s range."
      : height
        ? `Reference angle · ${fixed((Math.asin(v / length) * 180) / Math.PI, 3)}°`
        : `Reference height · ${fixed(length * Math.sin((v * Math.PI) / 180))} mm`;
}

export function runControls(r: Run) {
  const actions = r.plan.actions ?? [];
  const quick = actions
    .map((x, i) => `<button type="button" data-mark="${i}">${esc(x)}</button>`)
    .join("");
  const sustained =
    r.template === "EXP-03" || r.template === "CUSTOM"
      ? r.disturbance
        ? button("disturbance_end", "End disturbance", true)
        : button("disturbance_start", "Start disturbance")
      : "";
  const custom = r.template === "CUSTOM";
  return `${stepForm(r)}
 ${quick || sustained ? `<div class="expButtons">${quick}${sustained}</div>` : ""}
 <details data-key="annotation" ${custom ? "open" : ""}><summary>Record a marker or note</summary>
 <form id="expMark"><div class="expFields"><label>Record<select name="type"><option value="marker">Action or measurement</option><option value="note">Note</option><option value="retrospective">Retrospective note</option></select></label>
 <label>Applies to<select name="node"><option value="">Whole experiment</option>${r.nodes.map((x) => option(x)).join("")}</select></label></div>
 <div id="expValue" class="expFields"><label>Action<input name="label" maxlength="100" required></label>
 ${numeric("value", "Reference (optional)", 'step="any"')}<label>Unit<input name="unit" maxlength="24"></label>${source("provenance", "Reference source")}</div>
 ${notes}<button>Record marker</button></form></details>
 <details data-key="stop"><summary>Finish or abort</summary><p>Recording ends immediately. Earlier observations are preserved.</p>
 ${r.disturbance ? "<small>End the disturbance before finishing.</small>" : button("finish", "Finish experiment")} ${button("abort", "Abort experiment")}</details>`;
}

export function review(d: Detail) {
  const r = d.experiment,
    h = d.history,
    clock = siteClock(r.context.timezone);
  const stamp = (t?: number) => (t ? esc(clock.stamp(t)) : "—");
  const stepRows = (r.steps ?? []).map((s, i) => [
    String(i + 1),
    target(r.plan.steps![i]),
    s.status ?? (s.started_at ? "In progress" : "Not started"),
    s.confirmed_at
      ? (s.value == null
          ? "Action only" + (s.provenance ? " · " + reference(s) : "")
          : reference(s)) +
        "<small>" +
        stamp(s.confirmed_at) +
        "</small>"
      : "—",
    s.observe_from
      ? stamp(s.observe_from) +
        "<small>to " +
        (s.observe_until ? stamp(s.observe_until) : "open") +
        "</small>"
      : "—",
    s.ended_at && s.started_at
      ? duration((s.ended_at - s.started_at) / 1000)
      : "—",
  ]);
  const meta = `<p>Participants · ${r.nodes.map((n) => `<a href="#node/${encodeURIComponent(n)}">${esc(n)}</a>`).join(", ")} · <a href="#site/${encodeURIComponent(r.site)}">Site assessment</a></p>
 ${r.notes ? `<p class="expNotes">${esc(r.notes)}</p>` : ""}
 ${stepRows.length ? table(["Step", "Target", "Status", "Confirmed", "Observation interval", "Step duration"], stepRows, "") : ""}
 <details data-key="config"><summary>Starting configuration</summary><pre>${esc(JSON.stringify({ parameters: r.parameters, ...r.context }, null, 2))}</pre></details>`;
  const changes = h.nodes
    .flatMap((x) => [
      x.baseline_changed && x.node + " baseline changed",
      x.maintenance_changed && x.node + " maintenance changed",
      x.calibration_due &&
        x.node + " calibration change scheduled within this run",
      !x.MOT &&
        !x.ENV &&
        r.ended_at &&
        x.node + " has no stored motion or environment readings",
    ])
    .filter(Boolean);
  if (h.policy_changed) changes.push("Site policy changed");
  const span = (s?: Span) =>
    s ? stamp(s.first) + " – " + stamp(s.last) : "No readings";
  const availability = `${changes.length ? `<p class="warn">${esc(changes.join(" · "))}</p>` : ""}
 ${h.outside_retention ? '<p class="warn">Part of this run is outside the retention window.</p>' : ""}
 ${!h.first_assessment ? "<p>No assessment samples in this interval.</p>" : ""}
 ${h.assessment_edge_gap ? "<p>Assessment history is missing near the start or end of this interval.</p>" : ""}
 <details data-key="coverage"><summary>Available history · ${h.retention_days} day retention</summary>
 <p>First and last stored readings can include delayed or invalid data. Gaps may exist between them.</p>
 ${table(
   ["Node", "Motion", "Environment"],
   h.nodes.map((n) => [esc(n.node), span(n.MOT), span(n.ENV)]),
   "",
 )}
 ${h.first_assessment ? `<p>Assessment samples · ${stamp(h.first_assessment)} – ${stamp(h.last_assessment)}</p>` : ""}</details>`;
  return `${r.ended_at ? meta : `<details data-key="plan"><summary>Steps and participants</summary>${meta}</details>`}${availability}`;
}

export function timeline(d: Detail, before: number) {
  const clock = siteClock(d.experiment.context.timezone);
  const labels: Record<string, string> = {
    start: "Experiment started",
    confirm: "Confirmed",
    extend: "Extended by 60 s",
    advance: "Step finished",
    skip: "Step skipped",
    disturbance_start: "Disturbance started",
    disturbance_end: "Disturbance ended",
    finish: "Completed",
    abort: "Aborted",
    note: "Note",
    retrospective: "Retrospective note",
    clarification: "Retrospective clarification",
  };
  return (
    `<h2>Timeline</h2><small>Newest first · Server receipt times · ${esc(clock.zone)}</small>` +
    table(
      ["Time", "Action", "Reference", "Notes"],
      d.events.map((e) => [
        esc(clock.stamp(e.at)),
        esc(e.label || labels[e.type]) +
          (e.step &&
          d.experiment.template === "EXP-05A" &&
          ["advance", "confirm", "skip", "extend"].includes(e.type)
            ? " · " + esc(d.experiment.plan.steps![e.step - 1].label)
            : "") +
          (e.step || e.node
            ? `<small>${[e.step ? "Step " + e.step : "", e.node].filter(Boolean).map(esc).join(" · ")}</small>`
            : ""),
        e.type === "confirm" && e.value == null
          ? "Action only" + (e.provenance ? " · " + reference(e) : "")
          : reference(e),
        `<span class="expNotes">${esc(e.notes ?? "")}</span>`,
      ]),
      "No events in this page.",
    ) +
    pages(before, d.next_before)
  );
}
export const pages = (before: number, next?: number) =>
  `<div class="expButtons">${before ? '<button data-before="0">Latest</button>' : ""}${next ? `<button data-before="${next}">Older</button>` : ""}</div>`;
