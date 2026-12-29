import {
  escapeText as esc,
  fixed,
  table,
  rangeLabel,
  type SoilRange,
} from "./ui";
import { duration } from "./diagnostics";
import { notice, deliveryStatus, type Receipt } from "./notifications";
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
  short_receipt_span?: boolean;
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
  calibration_range?: SoilRange;
  components?: Record<"level" | "trend", Metric>;
  calibration?: {
    dry_adc?: number;
    wet_adc?: number;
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
  initial_normal_s: number;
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
type ReleaseBlock = {
  code: string;
  node?: string;
  channel?: string;
  quality?: string;
  value?: number;
  unit?: string;
  below?: number;
};
export type View = {
  site: string;
  name: string;
  summary?: Sites["summaries"][string];
  state: string;
  quality: string;
  assessment_quality: string;
  supported: boolean;
  support_rule?: string;
  required_sources?: Record<string, number>;
  recovery?: {
    status: "pending" | "blocked" | "ready";
    target: string;
    required_ms: number;
    eligible_ms: number;
    blockers: ReleaseBlock[];
  };
  entered_at?: number;
  time_in_state_ms: number;
  last_transition_id?: number;
  last_rule?: string;
  last_eligible_at?: number;
  last_evidence_at?: number;
  last_support_at?: number;
  last_interruption?: {
    at: number;
    rule: string;
    node?: string;
    reason: string;
    blocked?: string[];
  };
  mode: string;
  policy_digest: string;
  entry_policy_digest?: string;
  configuration_changed: boolean;
  assessment: Assessment;
  movement: Movement[];
  reasons: string[];
  blocked: string[];
  clearance_blocks: string[];
  minimum_observation_coverage?: number;
  clearance_coverage: number;
  clearance_score_ceiling: number;
  active_overrides: string[];
  candidates: Candidate[];
  resets: { rule: string; node?: string; reason: string }[];
};
export type Warnings = {
  reset_tokens?: Record<string, string>;
  notification_mode?: string;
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
  notification?: Receipt;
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
    reset?: {
      actor?: string;
      reason?: string;
      previous_transition_id: number;
    };
    candidate?: Candidate;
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
export const stateName = (state: string) =>
  state === "UNASSESSED" ? "Awaiting assessment" : state;
export const modeLabel = (mode: string) =>
  mode === "shadow"
    ? "Shadow mode"
    : mode === "experimental"
      ? "Experimental mode"
      : words(mode);
const messages: Record<string, string> = {
  administrative_reset: "Administrative reset",
  initial_normal: "Initial monitoring conditions held",
  recovery_confirmed: "Recovery conditions held",
  progressive_critical: "Progressive movement confirmed",
  score_watch: "The score stayed at or above the watch threshold",
  score_warning: "Sustained warning score with supporting movement",
  score_critical: "Sustained critical score with supporting movement",
  inclination_watch: "Sustained inclination reached the watch threshold",
  inclination_warning: "Sustained inclination reached the warning threshold",
  inclination_critical: "Sustained inclination reached the critical threshold",
  movement_required: "Eligible movement evidence is required",
  movement_below_threshold: "Movement is below the required threshold",
  score_below_threshold: "Score below the threshold",
  score_evidence_unavailable: "Score evidence is no longer eligible",
  progress_unconfirmed: "Continued movement is unconfirmed",
  vibration_only: "Vibration alone cannot trigger a watch",
  displacement_persists: "Inclination has not fallen below the limit",
  rate_not_clear: "The movement rate is missing or too high",
  release_score_not_met:
    "The clearance ceiling has not fallen below the release score",
  higher_candidate_active: "An escalation is pending",
  original_source_missing: "A source required at entry is missing",
  sensor_disagreement: "Sensors disagree within a comparison group",
  maintenance_active: "Monitoring is paused for one or more nodes",
  stale_evidence: "Recent evidence is unavailable",
  insufficient_evidence: "Too few eligible observations for clearance",
  movement_incomplete: "Incomplete movement evidence",
  ineligible_clock: "Observation timing is ineligible",
  insufficient_coverage: "Insufficient observation coverage",
  insufficient_history: "Waiting for enough history",
  insufficient: "Too few recent readings",
  trend_unavailable: "Trend unavailable",
  tilt_unavailable: "Requires current inclination",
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
  delayed:
    "Delayed observations excluded from live assessment. Readings remain in history.",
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
  missing_environment: "Environmental measurements are unavailable",
  missing_movement: "Motion measurements are unavailable",
  clock_reversed: "Observation time moved backwards",
  policy_changed: "The monitoring policy changed",
  evaluator_started: "Monitoring restarted",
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
export function explain(code?: string): string {
  if (!code) return "Reason unavailable";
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
  return `<strong class="level ${value}">${esc(stateName(state) || "State unavailable")}${retained && value !== "UNASSESSED" ? " · Retained" : ""}</strong>`;
}
export function score(r?: Assessment, detail = false) {
  const label = "Slope Anomaly Index";
  if (!r || r.status === "unavailable" || !r.available_weight)
    return label + " unavailable";
  if (r.status === "complete" && r.sai != null)
    return `${label} <b>${r.sai.toFixed(1)} / 100</b><small>All scoring inputs available</small>`;
  return `Partial score <b>${r.observed_contribution.toFixed(1)} points</b><small>${pct(r.available_weight)} of scoring inputs available by weight${detail ? " · Range " + r.lower_bound.toFixed(1) + "–" + r.upper_bound.toFixed(1) : ""}</small>`;
}
export function counts(s?: View["summary"]) {
  if (!s) return "Reporting counts unavailable";
  return (
    [
      s.eligible
        ? `${s.reporting} of ${s.eligible} ${s.eligible === 1 ? "node" : "nodes"} reporting`
        : "",
      s.maintenance ? s.maintenance + " in maintenance" : "",
    ]
      .filter(Boolean)
      .join(" · ") || "No eligible nodes"
  );
}

const scoreCheck = (code: string) => /^(watch|warning|critical):/.test(code);
const releaseLimits = (p: Profile, state: string) =>
  state === "CRITICAL" ? p.critical : state === "WARNING" ? p.warning : p.watch;

export function observationStatus(m: Metric, minimum?: number) {
  const coverage =
    m.coverage == null ? "" : pct(m.coverage) + " observation coverage";
  if (m.quality === "insufficient_coverage") {
    return [
      coverage || explain(m.quality),
      minimum == null ? "" : pct(minimum) + " required",
      m.short_receipt_span ? "Readings arrived too close together" : "",
    ]
      .filter(Boolean)
      .join(" · ");
  }
  return [
    m.available && m.quality === "good" ? "" : explain(m.quality),
    coverage,
  ]
    .filter(Boolean)
    .join(" · ");
}

// Only present failures supplied by this evaluation. A complete score
// can omit a second mount which is mandatory for initial NORMAL.
function blockText(code: string, v: View, p: Profile) {
  const [key, arg] = code.split(":");
  const limits = releaseLimits(p, v.state);
  const m = v.movement?.find((x) => x.node === arg);
  if (key === "displacement_persists" && m)
    return `${arg} inclination is ${fixed(m.inclination_deg)}°. ${v.state === "UNASSESSED" ? "Initial NORMAL" : "Clearance"} requires less than ${limits.release_deg}°.`;
  if (key === "rate_not_clear" && m)
    return m.rate_deg_min == null
      ? `Waiting for the inclination trend on ${arg}.`
      : `${arg} inclination trend is ${fixed(m.rate_deg_min)}°/min. It must be below ${p.release_deg_min}°/min.`;
  if (key === "release_score_not_met")
    return `The clearance score ceiling is ${v.clearance_score_ceiling.toFixed(1)} points. It must be below ${limits.release_score}.`;
  if (key === "movement_incomplete" && arg) {
    const [id, channel] = arg.split("/");
    const f = v.assessment.nodes?.find((n) => n.node === id)?.features[channel];
    if (f?.quality === "baseline_required")
      return `Waiting for an inclination baseline on ${id}.`;
    const cause = f?.available
      ? explain("ineligible_clock")
      : f
        ? observationStatus(f, v.minimum_observation_coverage)
        : explain("movement_incomplete");
    return `${id} · ${names[channel] ?? "Motion"} · ${cause}`;
  }
  if (
    !Object.hasOwnProperty.call(messages, key) &&
    !/^missing_[TDSRV]$/.test(key)
  )
    return "Unrecognized assessment check. See diagnostic codes.";
  return explain(code);
}
function releaseText(x: ReleaseBlock, v: View, brief = false) {
  const id = x.node;
  const channel = names[x.channel ?? ""] ?? "Evidence";
  const suffix = units[x.unit ?? ""] ?? " points";
  if (x.value != null && x.below != null) {
    const score = x.code === "release_score_not_met";
    if (brief)
      return (
        "Recovery blocked by " +
        (score ? "the clearance score" : channel.toLowerCase())
      );
    const name = score
      ? "Clearance score ceiling"
      : id + " " + channel.toLowerCase();
    return `${name} is ${fixed(x.value, score ? 1 : 2)}${suffix}. Recovery to ${v.recovery!.target} requires less than ${x.below}${suffix}.`;
  }
  if (
    x.code === "original_source_missing" ||
    x.code === "movement_incomplete"
  ) {
    const metric = v.assessment.nodes?.find((n) => n.node === id)?.features[
      x.channel ?? ""
    ];
    const reason =
      metric && !metric.available
        ? observationStatus(metric, v.minimum_observation_coverage)
        : x.quality
          ? explain(x.quality)
          : "No eligible observation";
    if (brief)
      return x.quality === "delayed"
        ? "Recent measurements arrived late on " + id
        : "Waiting for " + channel.toLowerCase() + " from " + id;
    const source =
      x.code === "original_source_missing" ? "Original source " : "";
    return `${source}${id} · ${channel} · ${reason}`;
  }
  if (x.code === "rate_not_clear")
    return "Waiting for the inclination trend on " + id + ".";
  if (x.code === "baseline_changed" || x.code === "calibration_changed")
    return `${explain(x.code)} on ${id} since entry.`;
  if (x.code.startsWith("missing_"))
    return channel + " · " + explain(x.quality);
  return explain(x.code);
}
function clearance(v: View, p: Profile) {
  if (v.recovery) {
    const original = new Set(
      v.recovery.blockers
        .filter((x) => x.code === "original_source_missing")
        .map((x) => x.node + "/" + x.channel),
    );
    const failures = v.recovery.blockers.filter(
      (x) =>
        x.code !== "movement_incomplete" ||
        !original.has(x.node + "/" + x.channel),
    );
    return [...new Set(failures.map((x) => releaseText(x, v)))];
  }
  const blocks = [
    ...new Set([...(v.clearance_blocks ?? []), ...(v.blocked ?? [])]),
  ].filter((x) => x && !scoreCheck(x));
  const preferred = [
    "maintenance_active",
    "original_source_missing",
    "baseline_changed",
    "calibration_changed",
    "displacement_persists",
    "sensor_disagreement",
    "movement_incomplete",
    "missing_",
    "rate_not_clear",
  ];
  const first = preferred
    .map((key) => blocks.find((x) => x.startsWith(key)))
    .find(Boolean);
  if (first) blocks.unshift(...blocks.splice(blocks.indexOf(first), 1));
  return [...new Set(blocks.map((x) => blockText(x, v, p)))];
}

export function mainReason(v: View, p: Profile, brief = false) {
  if (v.quality === "paused") return "Monitoring is paused for maintenance.";
  const c = candidates(v)[0];
  if (c?.rule === "initial_normal") return "Collecting stable observations.";
  if (v.recovery) {
    const r = v.recovery;
    if (r.status === "pending")
      return brief
        ? ""
        : "Clearance conditions are met. Collecting eligible observations.";
    if (r.status === "ready")
      return brief
        ? "Awaiting recovery timing"
        : "Clearance conditions are met. Recovery timing can begin at the next evaluation.";
    if (!v.supported && r.blockers.length) {
      const x = r.blockers[0];
      const selected = v.assessment.features.T?.node;
      const alternate =
        x.code === "original_source_missing" &&
        ["T", "D"].includes(x.channel ?? "") &&
        selected &&
        selected !== x.node;
      return (
        releaseText(x, v, brief) +
        (alternate && !brief ? " · Current inclination from " + selected : "")
      );
    }
    if (v.support_rule?.startsWith("score_"))
      return "Current score and eligible observations support " + v.state + ".";
  }
  const first = clearance(v, p)[0];
  const unconfirmed = v.state === "UNASSESSED";
  if (unconfirmed && !c)
    return (
      first || "No confirmation reason reported. Check assessment details."
    );
  const reason = v.assessment.reasons?.find(
    (s) =>
      s && !s.endsWith("provisional_calibration") && !s.startsWith("site:"),
  );
  if (v.quality === "unavailable")
    return (
      first || (reason && explain(reason)) || "No recent eligible measurements."
    );
  if (v.support_rule || v.active_overrides?.length) {
    const [rule, node] = (v.support_rule || v.active_overrides[0]).split(":");
    const m = v.movement?.find((x) => x.node === node);
    if (m && rule.startsWith("inclination_"))
      return `${node} · ${fixed(m.inclination_deg)}° meets the ${rule.slice(12)} movement threshold.`;
    return "Movement override · " + words(rule) + " · " + node;
  }
  if (c?.rule === "recovery_confirmed")
    return "Collecting observations for recovery.";
  if (c?.rule.startsWith("score_"))
    return "The score meets the " + c.target.toLowerCase() + " threshold.";
  if (v.assessment.disagreements?.length) return explain("sensor_disagreement");
  if (v.quality === "insufficient" && first) return first;
  if (reason) return explain(reason);
  if (!v.supported) return first || explain("state_retained");
  return v.state === "NORMAL"
    ? "Current observations support this state."
    : "Current observations meet the warning criteria.";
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
      ? "Initial " + c.target
      : c.target + " candidate";
}
const seconds = (ms: number) => Number((ms / 1000).toFixed(1));
export const progress = (c: Candidate) =>
  c.rule === "initial_normal"
    ? `${Math.floor(c.eligible_ms / 100) / 10} of ${seconds(c.required_ms)} seconds`
    : `${Math.floor(c.eligible_ms / 100) / 10} / ${seconds(c.required_ms)} s`;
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
    return `Movement override · progressive movement · ${m?.rate_deg_min == null ? "—" : fixed(m.rate_deg_min)}°/min · threshold ${p.critical_deg_min}°/min · ${source}`;
  if (c.rule.startsWith("inclination_"))
    return `Movement override · ${m?.inclination_deg.toFixed(2) ?? "—"}° · threshold ${limits.inclination_deg}° · ${source}`;
  return words(c.rule) + " · " + source;
}
function candidateView(c: Candidate, p: Profile, v: View) {
  return `<div class="candidate"><div><b>${esc(candidateLabel(c))}</b><span>${progress(c)} ${c.rule === "initial_normal" ? "confirmed" : "eligible"}</span></div>
 <progress aria-label="${esc(candidateLabel(c))} eligible seconds" value="${c.eligible_ms}" max="${c.required_ms}"></progress>
 ${c.rule === "initial_normal" ? "" : `<small>${esc(candidateFacts(c, p, v.state, v.movement, v.assessment))}</small>`}</div>`;
}
const qualityLabels: Record<string, string> = {
  good: "Current observations",
  degraded: "Limited or provisional observations",
  insufficient: "Insufficient observations",
  unavailable: "No eligible observations",
  paused: "Monitoring paused",
};
export const qualityLabel = (key: string) =>
  Object.hasOwnProperty.call(qualityLabels, key)
    ? qualityLabels[key]
    : "Observation quality unavailable";

export function decision(v: View, w: Warnings, clock: Clock, stale: string) {
  const p = w.profile;
  const cs = stale ? [] : candidates(v),
    primary = cs[0];
  const initial = v.state === "UNASSESSED";
  const blocks = clearance(v, p);
  const incomplete = v.recovery
    ? v.recovery.blockers.some((x) => x.code === "movement_incomplete")
    : v.blocked?.some((x) => x?.startsWith("movement_incomplete:"));
  const checks = (v.blocked ?? []).filter(scoreCheck);
  const recovery = v.recovery
    ? v.recovery.status === "blocked"
    : levels.indexOf(v.state) >= 2 && !primary && blocks.length;
  const reason = stale || mainReason(v, p);
  const primaryBlock =
    recovery && !stale && (v.recovery ? !v.supported : reason === blocks[0]);
  const rest =
    primaryBlock && v.recovery && v.quality !== "paused"
      ? blocks.slice(1)
      : blocks;
  const reset = v.last_interruption;
  const list = (items: string[]) =>
    items.length
      ? "<ul>" + items.map((x) => "<li>" + esc(x) + "</li>").join("") + "</ul>"
      : "";
  const stamp = (t: number) => esc(clock.stamp(t));
  const observation = (t: number) => {
    const age = w.now - t;
    if (stale || age < 0 || age >= 60000) return stamp(t);
    return `<span title="${stamp(t)}">${age < 2000 ? "Just now" : duration(age / 1000) + " ago"}</span>`;
  };
  const retained = !initial && (!!stale || !v.supported);
  const limits = releaseLimits(p, v.state);
  const diagnostic = {
    mode: v.mode,
    state: v.state,
    quality: v.quality,
    assessment_quality: v.assessment_quality,
    policy: v.policy_digest,
    entry: v.entry_policy_digest,
    reasons: v.reasons,
    support_rule: stale ? undefined : v.support_rule,
    recovery: stale ? undefined : v.recovery,
    required_sources: v.required_sources,
    clearance_blocks: v.clearance_blocks,
    blocked: v.blocked,
    resets: v.resets,
    last_interruption: reset,
    candidates: cs,
  };
  return `<div class="decisionGrid"><div>
 <h2>${level(v.state, retained)}</h2>
 <p>${primaryBlock ? "<b>Recovery blocked</b> · " : ""}${esc(reason)}</p>
 <small>${esc(counts(v.summary))}${stale ? " · Last snapshot" : initial ? "" : " · " + qualityLabel(v.quality)}</small>
 </div><div>
 <div class="scoreLine">${stale ? "Current Slope Anomaly Index unavailable" : score(v.assessment, true)}</div>
 ${!stale && v.assessment.status === "partial" ? '<details data-key="bounds"><summary>How to read the range</summary>The upper limit adds the maximum missing points for this selection. The range does not measure confidence or predict future readings.</details>' : ""}
 ${primary ? `<div class="nextStep">${candidateView(primary, p, v)}</div>` : ""}
 ${
   cs.length > 1
     ? `<details data-key="alternatives"><summary>Other candidates (${cs.length - 1})</summary>${cs
         .slice(1)
         .map((c) => candidateView(c, p, v))
         .join("")}</details>`
     : ""
 }
 </div></div>
 ${
   initial && v.last_rule !== "administrative_reset"
     ? ""
     : `<div class="decisionTimes">
 ${v.entered_at ? `<div><small>Entered${stale ? "" : " · " + duration(v.time_in_state_ms / 1000) + " in state"}</small>${stamp(v.entered_at)}</div>` : ""}
 ${
   retained
     ? `<div><small>Last supporting observation</small>${v.last_support_at ? stamp(v.last_support_at) : "Time unavailable"}</div>`
     : v.last_evidence_at
       ? `<div><small>Last eligible observation</small>${observation(v.last_evidence_at)}</div>`
       : ""
 }
 ${v.last_rule ? `<div><small>Reason at entry</small>${esc(explain(v.last_rule))}${v.last_transition_id ? ` · <button type="button" class="entry" aria-label="Inspect transition ${v.last_transition_id}">#${v.last_transition_id}</button>` : ""}${v.configuration_changed ? " · Earlier configuration" : ""}</div>` : ""}
 </div>`
 }
 <small class="monitoring">${notice(w.notification_mode)}</small>
 <details data-key="checks"><summary>Assessment details</summary>
 <p>${esc(modeLabel(v.mode))} · ${esc(p.id)} v${p.version}${w.evaluated_at ? " · Last successful evaluation " + stamp(w.evaluated_at) : ""}</p>
 ${
   stale
     ? "<p>Progress unavailable. Values describe the last snapshot.</p>"
     : `<p>${qualityLabel(v.quality)}${v.last_evidence_at ? " · Last eligible observation " + stamp(v.last_evidence_at) : ""}</p>
 <p>${initial ? "Initial NORMAL requires " + p.initial_normal_s + " eligible seconds" : v.recovery ? "Recovery to " + esc(v.recovery.target) + " requires " + seconds(v.recovery.required_ms) + " eligible seconds" : "Clearance requirements"} · score ceiling below ${limits.release_score} · inclination below ${limits.release_deg}° · trend below ${p.release_deg_min}°/min</p>
 ${v.recovery && v.required_sources ? `<p>Sources required since escalation · ${esc([...new Set(Object.keys(v.required_sources).map((k) => k.split("/")[0]))].join(", "))}<br>Current score sources · ${esc(v.assessment.contributing_nodes?.join(", ") || "None")}</p>` : ""}
 <p>Scoring inputs by weight ${pct(v.assessment.available_weight)} · Eligible weight for clearance ${pct(v.clearance_coverage)} (${pct(p.minimum_clear_fraction)} required) · Clearance score ceiling ${v.clearance_score_ceiling.toFixed(1)} points</p>
 ${incomplete ? "<p>One node can supply the score. Clearance requires inclination, trend and vibration readings from every expected stationary motion node.</p>" : ""}
 ${rest.length ? "<b>" + (initial ? "Initial NORMAL blocked" : rest.length < blocks.length ? "Other recovery checks" : recovery ? "Recovery blocked" : "Clearance checks") + "</b>" + list(rest) : ""}
 ${v.active_overrides?.length ? "<b>Active movement overrides</b>" + list(v.active_overrides.map((x) => words(x).replace(":", " · "))) : ""}
 ${checks.length ? "<b>Score checks</b>" + list(checks.map(explain)) : ""}
 ${
   reset
     ? `<p>Last interruption · ${stamp(reset.at)} · ${esc(words(reset.rule))} · ${esc(explain(reset.reason))} ${esc(reset.node ?? "")}</p>${list((reset.blocked ?? []).map(explain))}`
     : list(
         (v.resets ?? []).map(
           (x) =>
             "Interrupted · " +
             words(x.rule) +
             " · " +
             explain(x.reason) +
             " " +
             (x.node ?? ""),
         ),
       )
 }`
 }
 <details data-key="codes"><summary>Diagnostic codes</summary><pre>${esc(JSON.stringify(diagnostic, null, 2))}</pre></details></details>`;
}
function measurement(m: Metric) {
  if (!m.available || m.value == null) return "—";
  const precision = m.unit.includes("percent") ? 1 : 2;
  return (
    fixed(m.value, precision, m.unit.endsWith("/min")) +
    esc(units[m.unit] ?? m.unit)
  );
}
export function contributions(r: Assessment, clock: Clock, minimum?: number) {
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
      const status = observationStatus(m, minimum);
      const exclusions =
        m.quality === "no_eligible_source" && (key === "T" || key === "D")
          ? (r.nodes ?? []).flatMap((n) => {
              const part = n.features[key];
              return !part || part.available || part.quality === "unsupported"
                ? []
                : [
                    `<small>${esc(n.node)} · ${esc(observationStatus(part, minimum))}</small>`,
                  ];
            })
          : [];
      rows.push([
        esc(title) +
          (f.calibration?.provisional && title === names[key]
            ? `<small>Provisional calibration${key === "S" && f.components ? " for level and trend" : ""}</small>`
            : ""),
        measurement(m) +
          (title === names.S && f.calibration_range?.clamped
            ? `<small>${rangeLabel(f.calibration_range.status)}. Further ADC changes may leave the relative level unchanged.</small>`
            : "") +
          (exclusions.length
            ? exclusions.join("")
            : status
              ? `<small>${esc(status)}</small>`
              : ""),
        m.score?.toFixed(1) ?? "—",
        `${points == null ? "—" : points.toFixed(2)}${max !== "" ? " / " + max : ""}${points == null ? "" : `<meter aria-label="${esc(title)} contribution out of 100 points" min="0" max="100" value="${points}"></meter>`}`,
        f.node
          ? `<a href="#node/${encodeURIComponent(f.node)}">${esc(f.node)}</a>`
          : "—",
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
      if (
        key === "S" &&
        f.calibration_range &&
        c.dry_adc != null &&
        c.wet_adc != null
      )
        more.push(
          `<li>${esc(f.calibration_range.input_adc)} filtered ADC · ${rangeLabel(f.calibration_range.status)} · Dry ${esc(c.dry_adc)} / wet ${esc(c.wet_adc)}</li>`,
        );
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
 <details data-key="measurements"><summary>Measurement details</summary>${esc(r.profile)} v${r.version} · ${esc(r.status)} · ${esc(clock.stamp(r.at))}<ul>${more.join("")}</ul>
 <small>Observation coverage measures the share of each time window covered by eligible readings. Wetting trend uses percentage points per minute (pp/min). Point bars share a 100-point scale. Surface wetness measures time on a wet plate.</small>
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
  if (d.reset) {
    const reset = d.reset;
    return `<details data-key="event-${e.id}"><summary><span>${esc(clock.stamp(e.at))}</span><b>${esc(stateName(d.previous_state))} → ${level(d.state)}</b><span>Administrative reset</span></summary>
 <p>Reset #${e.id} during site maintenance · Previous decision #${reset.previous_transition_id}</p>
 ${reset.actor ? `<p>${esc(reset.actor)} · ${esc(reset.reason)}</p>` : ""}
 <small>Physical recovery was unconfirmed. No recovery notification was sent.</small></details>`;
  }
  if (!c) return `<p>Decision #${e.id} · Evidence unavailable</p>`;
  const sources = [
    ...new Set(Object.keys(c.evidence).map((k) => k.split("/")[0])),
  ];
  return `<details data-key="event-${e.id}"><summary><span>${esc(clock.stamp(e.at))}</span><b>${esc(stateName(d.previous_state))} → ${level(d.state)}</b><span>${esc(explain(c.rule))}</span><span>${score(r)}</span><span>${esc(sources.join(", "))}</span></summary>
 <p>Decision #${e.id} · ${esc(modeLabel(d.mode))} · ${esc(d.quality)} evidence · assessment ${esc(d.assessment_quality)}</p>
 ${e.notification ? `<p>Notification #${e.notification.id} · ${esc(deliveryStatus(e.notification.status))}${e.notification.delivered ? " · " + esc(clock.stamp(e.notification.delivered)) : ""} · Attempts ${e.notification.attempts}${e.notification.error ? " · " + esc(e.notification.error) : ""}</p>` : "<small>No notification record for this decision.</small>"}
 <p>${esc(candidateFacts(c, profile, d.previous_state, d.movement, r))} · ${progress(c)} eligible</p>
 <p>Candidate began ${esc(clock.stamp(c.started_at))}</p>
 <ul>${Object.entries(c.evidence)
   .map(
     ([key, x]) =>
       `<li>${esc(key)} · captured ${esc(clock.stamp(x.at))} · received ${esc(clock.stamp(x.seen))} · ${seconds(x.eligible_ms)} s eligible</li>`,
   )
   .join("")}</ul>
 ${(d.movement ?? []).map((m) => `<p>${esc(m.node)} · ${fixed(m.inclination_deg)}° · ${m.rate_deg_min == null ? "Trend unavailable" : fixed(m.rate_deg_min) + "°/min"} · baseline revision ${m.baseline_revision}</p>`).join("")}
 <p>${esc(d.profile)} v${d.version} · ${esc(d.scoring_profile)} v${d.scoring_version} · ${esc(c.rule)}<br><small>Policy ${esc(e.policy_digest)}</small></p>
 ${contributions(r, clock)}</details>`;
}
