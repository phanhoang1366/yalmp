import { escapeText as esc, table } from "./ui";
import { duration } from "./diagnostics";
import type { Clock } from "./time";
import type { Sites } from "./assessment";

export type Metric = {
  value: number | null;
  score: number | null;
  unit: string;
  quality: string;
  available: boolean;
  at?: number;
  window_s?: number;
  samples: number;
  coverage?: number;
  eligible_ms?: number;
  active_ms?: number;
  component_weight?: number;
  component_contribution?: number;
};
type Feature = Metric & {
  node?: string;
  selection?: string;
  weight: number;
  available_weight: number;
  contribution: number | null;
  baseline_revision?: number;
  components?: Record<"level" | "trend", Metric>;
  calibration?: {
    version: number;
    reference: string;
    provisional: boolean;
    effective_at: string;
    method: string;
  };
};
type Assessment = {
  status: string;
  quality: string;
  at: number;
  profile: string;
  version: number;
  sai: number | null;
  observed_contribution: number;
  available_weight: number;
  lower_bound: number;
  upper_bound: number;
  features: Record<string, Feature>;
  reasons: string[];
  contributing_nodes: string[];
  disagreements: {
    feature: string;
    comparison_group: string;
    low_node: string;
    high_node: string;
    points: number;
  }[];
  nodes: {
    node: string;
    comparison_group?: string;
    connectivity: string;
    features: Record<string, Feature>;
  }[];
};
type Tier = {
  score: number;
  inclination_deg: number;
  release_score: number;
  release_deg: number;
};
export type Profile = {
  id: string;
  version: number;
  scoring_profile: string;
  scoring_version: number;
  interval_ms: number;
  max_stall_ms: number;
  critical_deg_min: number;
  release_deg_min: number;
  minimum_clear_fraction: number;
  watch: Tier;
  warning: Tier;
  critical: Tier;
};
type Proof = {
  at: number;
  seen: number;
  eligible_ms: number;
  revision?: number;
};
type Candidate = {
  rule: string;
  node?: string;
  target: string;
  started_at: number;
  required_ms: number;
  eligible_ms: number;
  evidence: Record<string, Proof>;
};
type Movement = {
  node: string;
  inclination_deg: number;
  rate_deg_min: number | null;
  recent_deg_min: number | null;
  baseline_revision: number;
};
export type View = {
  site: string;
  name: string;
  summary?: Sites["summaries"][string];
  state: string;
  quality: string;
  assessment_quality: string;
  supported: boolean;
  entered_at?: number;
  time_in_state_ms: number;
  last_transition_id?: number;
  last_rule?: string;
  last_eligible_at?: number;
  last_evidence_at?: number;
  mode: string;
  policy_digest: string;
  entry_policy_digest?: string;
  configuration_changed: boolean;
  assessment: Assessment;
  movement: Movement[];
  reasons: string[];
  blocked: string[];
  clearance_blocks: string[];
  clearance_coverage: number;
  clearance_score_ceiling: number;
  active_overrides: string[];
  candidates: Candidate[];
  resets: { rule: string; node?: string; reason: string }[];
};
export type Warnings = {
  mode: string;
  now: number;
  evaluated_at: number;
  error: string;
  sites: Record<string, View>;
  profile: Profile;
  last_commit_at: number;
  last_sample_at: number;
  sample_interval_ms: number;
  sample_errors: number;
  retention_days: number;
};
export type Transition = {
  id: number;
  site: string;
  at: number;
  policy_digest: string;
  detail: {
    mode: string;
    profile: string;
    version: number;
    scoring_profile: string;
    scoring_version: number;
    previous_state: string;
    state: string;
    quality: string;
    assessment_quality: string;
    candidate: Candidate;
    last_evidence_at?: number;
    assessment: Assessment;
    movement: Movement[];
    reasons: string[];
  };
};
export const levels = ["UNASSESSED", "NORMAL", "WATCH", "WARNING", "CRITICAL"];
export const names: Record<string, string> = {
  T: "Relative inclination",
  D: "Inclination trend",
  S: "Relative soil moisture",
  S_trend: "Wetting trend",
  R: "Surface wetness",
  V: "Vibration activity",
};
const units: Record<string, string> = {
  deg: "°",
  "deg/min": "°/min",
  relative_percent: "%",
  "pp/min": " pp/min",
  wet_percent: "%",
  active_percent: "%",
};
export const pct = (n: number) => Number((100 * n).toFixed(1)) + "%";
const words = (key: string) => key.replaceAll("_", " ");
export const modeLabel = (mode: string) =>
  mode === "shadow" ? "Shadow mode" : words(mode);
const messages: Record<string, string> = {
  initial_normal: "Initial monitoring conditions held",
  recovery_confirmed: "Recovery conditions held",
  progressive_critical: "Progressive movement confirmed",
  score_watch: "Observed points sustained the watch threshold",
  score_warning: "Sustained warning score with supporting movement",
  score_critical: "Sustained critical score with supporting movement",
  inclination_watch: "Sustained inclination reached the watch threshold",
  inclination_warning: "Sustained inclination reached the warning threshold",
  inclination_critical: "Sustained inclination reached the critical threshold",
  movement_required: "Eligible movement evidence is required",
  movement_below_threshold: "Movement is below the required threshold",
  score_below_threshold: "Observed points are below the threshold",
  score_evidence_unavailable: "Score evidence is no longer eligible",
  progress_unconfirmed: "Continued movement is unconfirmed",
  vibration_only: "Vibration alone cannot trigger a watch",
  displacement_persists: "Inclination remains above the release limit",
  rate_not_clear: "The movement rate is missing or too high",
  release_score_not_met:
    "The clearance ceiling has not fallen below the release score",
  higher_candidate_active: "An escalation is pending",
  original_source_missing: "A source required at entry is missing",
  sensor_disagreement: "Sensors disagree within a comparison group",
  maintenance_active: "Monitoring is paused for one or more nodes",
  stale_evidence: "Recent evidence is unavailable",
  insufficient_evidence: "Insufficient eligible coverage for clearance",
  movement_incomplete: "Incomplete movement evidence",
  ineligible_clock: "Observation timing is ineligible",
  insufficient_coverage: "Insufficient observation coverage",
  insufficient_history: "Waiting for enough history",
  insufficient: "Too few recent readings",
  trend_unavailable: "Trend unavailable",
  tilt_unavailable: "Inclination unavailable",
  baseline_required: "An inclination baseline is required",
  noisy: "Noisy measurements",
  no_readings: "No observations",
  awaiting_measurement: "Waiting for a new measurement",
  dynamic: "Motion is affecting orientation",
  unsupported: "Unsupported sensor",
  no_eligible_source: "No eligible source",
  uncalibrated: "Calibration required",
  provisional_calibration: "Provisional calibration",
  invalid: "Invalid measurement",
  delayed: "Delayed observations excluded",
  stale: "Stale observation",
  maintenance: "Excluded for maintenance",
  portable: "Portable deployment",
  disconnected: "Disconnected",
  good: "Available",
  evaluator_stale: "Evaluator updates are overdue",
  starting: "Evaluator starting",
  evaluation_failed: "Evaluation failed",
  persistence_failed: "Decision could not be saved",
  state_retained: "Current evidence does not support the retained level",
  awaiting_confirmation: "Waiting for confirmation",
  configuration_changed: "Configuration changed since entry",
  condition_cleared: "The condition cleared",
  evidence_lost: "Eligible evidence was lost",
  observation_gap: "Gap in observations",
  source_changed: "Evidence source changed",
  evaluator_stall: "Evaluation paused too long",
  clock_discontinuity: "Clock discontinuity",
  revision_changed: "Reference revision changed",
  session_changed: "Acquisition session changed",
  eligibility_changed: "Eligibility changed",
  baseline_changed: "Baseline changed",
  calibration_changed: "Calibration changed",
};
export function explain(code: string): string {
  const [key, ...args] = code.split(":");
  const k = key.replace(/^missing_/, "");
  const text = Object.hasOwnProperty.call(messages, key)
    ? messages[key]
    : Object.hasOwnProperty.call(names, k)
      ? names[k]
      : words(key);
  return [
    text,
    ...args.map((a) =>
      Object.hasOwnProperty.call(messages, a) ? messages[a] : a,
    ),
  ].join(" · ");
}
export function level(state: string, retained = false) {
  const value = levels.includes(state) ? state : "UNASSESSED";
  return `<strong class="level ${value}">${esc(state || "UNASSESSED")}${retained && value !== "UNASSESSED" ? " · Retained" : ""}</strong>`;
}
export function score(r?: Assessment, detail = false) {
  if (!r || r.status === "unavailable" || !r.available_weight)
    return "SAI unavailable";
  const coverage = `${pct(r.available_weight)} evidence coverage`;
  if (r.status === "complete" && r.sai != null)
    return `SAI <b>${r.sai.toFixed(1)} / 100</b><small>${coverage}</small>`;
  return `Observed contribution <b>${r.observed_contribution.toFixed(1)} points</b><small>${coverage}${detail ? " · Range " + r.lower_bound.toFixed(1) + "–" + r.upper_bound.toFixed(1) : ""}</small>`;
}
export const counts = (s?: View["summary"]) =>
  s
    ? `${s.reporting} of ${s.eligible} eligible nodes reporting · ${s.maintenance} in maintenance`
    : "Reporting counts unavailable";
export function mainReason(v: View, siteReason: string) {
  if (v.quality === "paused") return "Monitoring is paused for maintenance.";
  if (v.quality === "unavailable" && !v.supported)
    return siteReason || "No current eligible observations.";
  if (v.assessment.disagreements?.length) return explain("sensor_disagreement");
  if (siteReason) return siteReason;
  const reason = v.assessment.reasons?.find(
    (s) => !s.endsWith("provisional_calibration"),
  );
  if (reason) return explain(reason);
  if (!v.supported && v.state !== "UNASSESSED")
    return explain("state_retained");
  if (v.active_overrides?.length) {
    const [rule, node] = v.active_overrides[0].split(":");
    const m = v.movement?.find((x) => x.node === node);
    if (m && rule.startsWith("inclination_"))
      return `${node} · ${m.inclination_deg.toFixed(2)}° meets the ${rule.slice(12)} movement threshold.`;
    return "Movement override · " + words(rule) + " · " + node;
  }
  if (v.state === "UNASSESSED") return explain("awaiting_confirmation");
  return v.supported ? "Current evidence supports this state." : "";
}
export function candidates(v: View) {
  return [...(v.candidates ?? [])].sort(
    (a, b) => levels.indexOf(b.target) - levels.indexOf(a.target),
  );
}
export function candidateLabel(c: Candidate) {
  return c.rule === "recovery_confirmed"
    ? "Recovery to " + c.target
    : c.rule === "initial_normal"
      ? "Initial assessment for " + c.target
      : c.target + " candidate";
}
const seconds = (ms: number) => Number((ms / 1000).toFixed(1));
export const progress = (c: Candidate) =>
  `${seconds(c.eligible_ms)} / ${seconds(c.required_ms)} s`;
function candidateFacts(
  c: Candidate,
  p: Profile | undefined,
  state: string,
  motion: Movement[],
  r: Assessment,
) {
  const recovery =
    c.rule === "recovery_confirmed" || c.rule === "initial_normal";
  const tier = recovery ? (state === "UNASSESSED" ? "WATCH" : state) : c.target;
  const limits =
    tier === "WATCH"
      ? p?.watch
      : tier === "WARNING"
        ? p?.warning
        : tier === "CRITICAL"
          ? p?.critical
          : undefined;
  const m = motion?.find((x) => x.node === c.node);
  const source = Array.from(
    new Set(Object.keys(c.evidence).map((x) => x.split("/")[0])),
  ).join(", ");
  if (!limits || !p) return words(c.rule) + " · " + source;
  if (recovery)
    return `Clearance checks · score ceiling below ${limits.release_score} · inclination below ${limits.release_deg}° · rate below ${p.release_deg_min}°/min · ${source}`;
  if (c.rule.startsWith("score_"))
    return `Score rule · ${r.observed_contribution.toFixed(1)} points · threshold ${limits.score} · ${source}`;
  if (c.rule === "progressive_critical")
    return `Movement override · progressive movement · ${m?.rate_deg_min?.toFixed(2) ?? "—"}°/min · threshold ${p.critical_deg_min}°/min · ${source}`;
  if (c.rule.startsWith("inclination_"))
    return `Movement override · ${m?.inclination_deg.toFixed(2) ?? "—"}° · threshold ${limits.inclination_deg}° · ${source}`;
  return words(c.rule) + " · " + source;
}
function candidateView(c: Candidate, p: Profile, v: View) {
  return `<div class="candidate"><div><b>${esc(candidateLabel(c))}</b><span>${progress(c)} eligible</span></div>
 <progress aria-label="${esc(candidateLabel(c))} eligible seconds" value="${c.eligible_ms}" max="${c.required_ms}"></progress>
 <small>${esc(candidateFacts(c, p, v.state, v.movement, v.assessment))}</small></div>`;
}
export function decision(
  v: View,
  p: Profile,
  clock: Clock,
  reason: string,
  stale: string,
) {
  const cs = stale ? [] : candidates(v),
    primary = cs[0];
  const recovery = levels.indexOf(v.state) >= 2;
  const blocks = [
    ...new Set([
      ...(v.clearance_blocks ?? []),
      ...(v.blocked ?? []).filter((x) => !/^(watch|warning|critical):/.test(x)),
    ]),
  ];
  const first =
    blocks.find((x) =>
      /^(displacement_persists|original_source_missing|higher_candidate_active|rate_not_clear)/.test(
        x,
      ),
    ) ?? blocks[0];
  const reset = v.resets?.[0];
  const standby = reset
    ? `Interrupted · ${words(reset.rule)} · ${explain(reset.reason)}`
    : recovery && first
      ? `Recovery blocked · ${explain(first)}`
      : "No active transition candidate.";
  const dt = (t?: number) => (t ? esc(clock.stamp(t)) : "None recorded");
  const show = (list: string[]) =>
    [...new Set(list)].map((x) => `<li>${esc(explain(x))}</li>`).join("");
  const report = stale ? "Unavailable" : esc(v.quality);
  return `<div class="decisionGrid"><div>
 <small>Experimental warning · ${esc(modeLabel(v.mode))}</small>
 <h2>${level(v.state, !!stale || !v.supported)}</h2>
 <strong>Evidence quality · ${report}</strong>
 <p>${esc(stale || reason)}</p>
 <small>${esc(counts(v.summary))}${stale ? " · Last snapshot" : ""}</small>
 </div><div>
 <div class="scoreLine">${stale ? "Current SAI unavailable" : score(v.assessment, true)}</div>
 ${!stale && v.assessment.status === "partial" ? '<details data-key="bounds"><summary>How to read the range</summary>The limits add the missing points possible for the selected evidence. They describe this selection only. They do not estimate probability, confidence or future readings.</details>' : ""}
 <div class="nextStep">${primary ? candidateView(primary, p, v) : `<b>${stale ? "Progress unavailable" : esc(standby)}</b>`}</div>
 ${
   cs.length > 1
     ? `<details data-key="alternatives"><summary>Other candidates (${cs.length - 1})</summary>${cs
         .slice(1)
         .map((c) => candidateView(c, p, v))
         .join("")}</details>`
     : ""
 }
 </div></div>
 <div class="decisionTimes"><div><small>Entered${v.entered_at ? " · " + duration(v.time_in_state_ms / 1000) + " in state" : ""}</small>${dt(v.entered_at)}</div>
 <div><small>Last eligible observation${!stale && v.last_evidence_at && v.assessment.at >= v.last_evidence_at ? " · " + duration((v.assessment.at - v.last_evidence_at) / 1000) + " ago at evaluation" : ""}</small>${dt(v.last_evidence_at)}</div>
 <div><small>Entry decision</small>${v.last_rule ? esc(explain(v.last_rule)) : "No confirmed transition"}${v.last_transition_id ? ` · <button type="button" class="entry" aria-label="Inspect transition ${v.last_transition_id}">#${v.last_transition_id}</button>` : ""}${v.configuration_changed ? " · Earlier configuration" : ""}</div></div>
 <small>Experimental assessment for controlled monitoring. No external alerts are issued.</small>
 ${
   stale
     ? ""
     : `<details data-key="checks"><summary>Decision checks and interruptions</summary>
 <p>Clearance ceiling ${v.clearance_score_ceiling.toFixed(1)} points · ${pct(v.clearance_coverage)} coverage · ${pct(p.minimum_clear_fraction)} required</p>
 ${recovery && first ? "<b>Recovery blocked</b>" : ""}<ul>${show(blocks)}</ul>
 ${v.active_overrides?.length ? `<b>Active movement overrides</b><ul>${v.active_overrides.map((x) => "<li>" + esc(words(x).replace(":", " · ")) + "</li>").join("")}</ul>` : ""}
 ${v.blocked?.some((x) => /^(watch|warning|critical):/.test(x)) ? "<b>Score checks</b>" : ""}
 <ul>${show((v.blocked ?? []).filter((x) => /^(watch|warning|critical):/.test(x)))}</ul>
 ${v.resets?.map((x) => `<div>${esc(words(x.rule))} interrupted · ${esc(explain(x.reason))} ${esc(x.node ?? "")}</div>`).join("")}
 <details data-key="codes"><summary>Diagnostic codes</summary><pre>${esc(JSON.stringify({ policy: v.policy_digest, entry: v.entry_policy_digest, reasons: v.reasons, blocked: v.blocked, resets: v.resets, candidates: cs }, null, 2))}</pre></details></details>`
 }`;
}
function measurement(m: Metric) {
  if (m.value == null) return "—";
  const precision = m.unit.includes("percent") ? 1 : 2;
  return (
    (m.unit.endsWith("/min") && m.value > 0 ? "+" : "") +
    m.value.toFixed(precision) +
    esc(units[m.unit] ?? m.unit)
  );
}
export function contributions(r: Assessment, clock: Clock) {
  const rows: string[][] = [],
    more: string[] = [];
  for (const key of ["T", "D", "S", "R", "V"]) {
    const f = r.features[key];
    if (!f) continue;
    const metric = (
      title: string,
      m: Metric,
      weight?: number,
      points?: number | null,
    ) => {
      const max = weight == null ? "" : Number((100 * weight).toFixed(2));
      rows.push([
        esc(title) +
          (f.calibration?.provisional
            ? "<small>Provisional calibration</small>"
            : ""),
        measurement(m) +
          `<small>${esc(explain(m.quality))}${m.coverage == null ? "" : " · " + pct(m.coverage)}</small>`,
        m.score?.toFixed(1) ?? "—",
        `${points == null ? "—" : points.toFixed(2)}${max !== "" ? " / " + max : ""}${points == null ? "" : `<meter aria-label="${esc(title)} contribution out of 100 points" min="0" max="100" value="${points}"></meter>`}`,
        f.node ? esc(f.node) : "—",
      ]);
      more.push(
        `<li>${esc(title)} · ${m.at ? esc(clock.stamp(m.at)) : "No observation"} · ${m.samples} samples${m.window_s ? " over " + m.window_s + " s" : ""}${m.eligible_ms != null ? " · " + seconds(m.eligible_ms) + " s eligible" : ""} · ${esc(m.quality)}</li>`,
      );
    };
    if (key === "S" && f.components) {
      const { level, trend } = f.components;
      metric(
        names.S,
        level,
        level.component_weight,
        level.component_contribution,
      );
      metric(
        names.S_trend,
        trend,
        trend.component_weight,
        trend.component_contribution,
      );
      if (level.component_weight == null)
        metric("Combined soil evidence", f, f.weight, f.contribution);
    } else metric(names[key], f, f.weight, f.contribution);
    if (f.calibration) {
      const c = f.calibration;
      more.push(
        `<li>${names[key]} · ${esc(f.node ?? "")} · ${esc(c.reference)} v${c.version} · ${esc(c.method)} · ${esc(c.effective_at)}${c.provisional ? " · provisional" : ""}</li>`,
      );
    }
    if (f.baseline_revision)
      more.push(
        `<li>${names[key]} · ${esc(f.node ?? "")} · baseline revision ${f.baseline_revision}</li>`,
      );
  }
  return `${table(["Evidence", "Measurement", "Score", "Points", "Source"], rows, "No observed features.")}
 <details data-key="measurements"><summary>Measurement windows and references</summary>${esc(r.profile)} v${r.version} · ${esc(r.status)}<ul>${more.join("")}</ul>
 <small>Point bars share a 100-point scale. Relative soil moisture uses calibration references. Surface wetness measures time on a wet plate.</small>
 <p>${(r.reasons ?? []).map((x) => esc(explain(x))).join(" · ")}</p></details>`;
}
export function transition(
  e: Transition,
  profile: Profile | undefined,
  clock: Clock,
) {
  const d = e.detail,
    c = d.candidate,
    r = d.assessment;
  const sources = [
    ...new Set(Object.keys(c.evidence).map((k) => k.split("/")[0])),
  ];
  return `<details data-key="event-${e.id}"><summary><span>${esc(clock.stamp(e.at))}</span><b>${esc(d.previous_state)} → ${level(d.state)}</b><span>${esc(explain(c.rule))}</span><span>${score(r)}</span><span>${esc(sources.join(", "))}</span></summary>
 <p>Decision #${e.id} · ${esc(modeLabel(d.mode))} · ${esc(d.quality)} evidence · assessment ${esc(d.assessment_quality)}</p>
 <p>${esc(candidateFacts(c, profile, d.previous_state, d.movement, r))} · ${progress(c)} eligible</p>
 <p>Candidate began ${esc(clock.stamp(c.started_at))}</p>
 <ul>${Object.entries(c.evidence)
   .map(
     ([key, x]) =>
       `<li>${esc(key)} · captured ${esc(clock.stamp(x.at))} · received ${esc(clock.stamp(x.seen))} · ${seconds(x.eligible_ms)} s eligible</li>`,
   )
   .join("")}</ul>
 ${(d.movement ?? []).map((m) => `<p>${esc(m.node)} · ${m.inclination_deg.toFixed(2)}° · ${m.rate_deg_min == null ? "Trend unavailable" : m.rate_deg_min.toFixed(2) + "°/min"} · baseline revision ${m.baseline_revision}</p>`).join("")}
 <p>${esc(d.profile)} v${d.version} · ${esc(d.scoring_profile)} v${d.scoring_version} · ${esc(c.rule)}<br><small>Policy ${esc(e.policy_digest)}</small></p>
 ${contributions(r, clock)}</details>`;
}
