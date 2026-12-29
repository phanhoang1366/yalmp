import { local } from "./time";
import { fixed, rangeLabel, type SoilRange } from "./ui";
import { duration as elapsed } from "./diagnostics";
type Quality = {
  state: string;
  coverage: number;
  valid: number;
  invalid: number;
  seconds: number;
};
type Window = {
  motion: Quality;
  orientation: Quality;
  trend_deg_min?: number;
  change_deg?: number;
  impacts?: number;
  vibration_starts?: number;
  active_s?: number;
  peak_g?: number;
  median_rms_g?: number;
};
type Motion = {
  state: string;
  baseline_state: string;
  inclination_deg?: number;
  active?: boolean;
  recovery?: string;
  persistence_s?: number;
  recent?: Window;
  short?: Window;
  long?: Window;
  events?: Window;
  reference?: {
    revision: number;
    roll_deg: number;
    pitch_deg: number;
    established_at: number;
    coverage: number;
    samples: number;
    spread_deg: number;
    max_peak_g: number;
    max_rms_g: number;
  };
};
type Period = { quality: Quality; change_pp?: number; wet_s?: number };
type Sensor = {
  state: string;
  profile: { version: number; provisional: boolean };
  plate?: string;
  percent?: number;
  calibration_range?: SoilRange;
  continuous_s?: number;
  lower_bound?: boolean;
} & Partial<Record<"10m" | "1h" | "6h" | "24h", Period>>;
export type Site = {
  id: string;
  name: string;
  timezone?: string;
  nodes: { id: string; role?: string; comparison_group?: string }[];
};
export type MemberCheck = {
  discovered: boolean;
  last_received_at?: number;
  published_site?: string;
  deployment_mode?: string;
  capabilities: Record<string, boolean> | null;
  conflicts?: string[];
  baseline: "available" | "required" | "unknown" | "not_applicable";
  inputs: Record<string, string>;
  readiness:
    | "undiscovered"
    | "maintenance"
    | "no_inputs"
    | "unavailable"
    | "partial"
    | "ready";
};
type Summary = {
  state: string;
  eligible: number;
  reporting: number;
  maintenance: number;
  disconnected: number;
  last_valid_at?: number;
  missing_environment: boolean;
  missing_movement: boolean;
};
export type Sites = {
  sites: Site[];
  at: number;
  summaries: Record<string, Summary>;
  assessments: Record<
    string,
    {
      eligible: boolean;
      contributing?: boolean;
      connectivity?: string;
      preflight?: MemberCheck;
      movement: Motion;
      environment?: { soil?: Sensor; rain?: Sensor };
    }
  >;
};
const label = (v: string) =>
  v.charAt(0).toUpperCase() + v.slice(1).replaceAll("_", " ");

function siteHeading(root: HTMLElement, data: Sites, site: Site) {
  const s = data.summaries[site.id];
  const title = document.createElement("div"),
    heading = document.createElement("h2"),
    count = document.createElement("small");
  title.className = "siteTitle";
  heading.textContent = site.name;
  const counts = [];
  if (s.eligible)
    counts.push(
      s.reporting +
        " of " +
        s.eligible +
        " eligible " +
        (s.eligible === 1 ? "node" : "nodes") +
        " reporting",
    );
  if (s.maintenance) counts.push(s.maintenance + " in maintenance");
  const excluded = site.nodes.length - s.eligible - s.maintenance;
  if (excluded) counts.push(excluded + " ineligible");
  count.textContent = counts.join(" · ");
  title.append(heading, count);
  root.append(title);
  if (s.state === "available") return;
  const note = document.createElement("div"),
    state = document.createElement("strong");
  note.className = "siteNote";
  state.textContent = "Assessment " + s.state;
  note.append(state);
  const reason = siteReason(data, site);
  note.append(" · " + reason);
  if (s.state === "unavailable" && s.last_valid_at) {
    const last = document.createElement("small");
    last.textContent =
      "Last valid measurement " +
      elapsed((data.at - s.last_valid_at) / 1000) +
      " ago";
    last.title = local(s.last_valid_at);
    note.append(last);
  }
  root.append(note);
}

export function siteReason(data: Sites, site: Site) {
  const s = data.summaries[site.id];
  if (!s || s.state === "available") return "";
  const members = site.nodes.map((n) => data.assessments[n.id]);
  const usable = members.filter(
    (n) => n.eligible && n.connectivity !== "Disconnected",
  );
  let reason = "";
  if (s.state === "paused")
    reason = "All monitoring nodes are under maintenance.";
  else if (!s.eligible)
    reason = members.some((n) => n.movement.state === "portable")
      ? "Portable nodes cannot provide stationary movement measurements."
      : "No eligible sensors support this assessment.";
  else if (s.disconnected === s.eligible)
    reason = "All eligible nodes are disconnected.";
  else if (s.state === "unavailable") {
    if (
      usable.some((n) =>
        [n.movement, n.environment?.rain, n.environment?.soil].some(
          (x) => x?.state === "awaiting_measurement",
        ),
      )
    )
      reason = "Waiting for new measurements.";
    else if (
      usable.some(
        (n) =>
          n.movement.baseline_state === "baseline_required" &&
          n.movement.state === "available",
      )
    )
      reason = "An inclination baseline is required.";
    else if (usable.some((n) => n.environment?.soil?.state === "noisy"))
      reason = "Soil readings are too noisy for assessment.";
    else if (usable.some((n) => n.environment?.soil?.state === "insufficient"))
      reason = "There are too few recent soil readings.";
    else if (usable.some((n) => n.movement.state === "dynamic"))
      reason = "Motion is affecting the orientation estimate.";
    else if (
      usable.some(
        (n) =>
          n.movement.state === "invalid" ||
          n.environment?.soil?.state === "invalid" ||
          n.environment?.rain?.state === "invalid",
      )
    )
      reason = "Recent measurements are invalid or unconfirmed.";
    else if (
      usable.some(
        (n) =>
          n.movement.state === "stale" ||
          n.environment?.soil?.state === "stale" ||
          n.environment?.rain?.state === "stale",
      )
    )
      reason = "Measurements are stale.";
    else reason = "No recent measurements from eligible nodes.";
  } else if (s.missing_environment)
    reason = "Environmental measurements are unavailable.";
  else if (s.missing_movement)
    reason = "Movement measurements are unavailable.";
  else if (s.disconnected)
    reason =
      s.disconnected === 1
        ? "One eligible node is disconnected."
        : s.disconnected + " eligible nodes are disconnected.";
  else if (usable.some((n) => n.movement.state === "stale"))
    reason = "Some measurements are stale.";
  else if (
    usable.some((n) => n.movement.baseline_state === "baseline_required")
  )
    reason = "An inclination baseline is required.";
  else if (
    usable.some(
      (n) => n.movement.short?.orientation.state === "insufficient_history",
    )
  )
    reason = "Insufficient history for an inclination trend.";
  else if (s.reporting < s.eligible)
    reason = "Some nodes lack recent diagnostics.";
  else reason = "Some measurements are unavailable.";
  return reason;
}
const pct = (x: number) => (x * 100).toFixed(1) + "%";
const span = (s: number) =>
  s % 3600 === 0 && s > 0
    ? s / 3600 + " h"
    : s % 60 === 0 && s > 0
      ? s / 60 + " min"
      : s + " s";
const duration = (s: number) => {
  const whole = Math.round(s);
  if (whole < 60) return span(+s.toFixed(1));
  return Math.floor(whole / 60) + " min " + (whole % 60) + " s";
};
function measure(
  n: number | undefined,
  unit: string,
  q: Quality,
  precision = 2,
  signed = false,
) {
  return n == null ? label(q.state) : fixed(n, precision, signed) + unit;
}
export function renderSites(
  root: HTMLElement,
  data?: Sites,
  node?: string,
  stamp = local,
) {
  root.replaceChildren();
  if (!data) {
    if (!node) root.textContent = "Site measurements unavailable.";
    return;
  }
  for (const site of data.sites) {
    if (!node) {
      siteHeading(root, data, site);
      if (["paused", "unavailable"].includes(data.summaries[site.id].state))
        continue;
    }
    const group = document.createElement("div");
    group.className = "assessments";
    for (const { id } of site.nodes) {
      if (node && node !== id) continue;
      const {
        movement: m,
        environment: e,
        contributing,
      } = data.assessments[id];
      if (!node && !contributing) continue;
      if (node && m.state === "unsupported" && !e?.soil && !e?.rain) continue;
      const section = document.createElement("div");
      group.append(section);
      if (!node) {
        const name = document.createElement("strong");
        name.textContent = id;
        section.append(name);
      }
      const list = document.createElement("dl");
      section.append(list);
      function row(key: string, value: string) {
        const dt = document.createElement("dt"),
          dd = document.createElement("dd");
        dt.textContent = key;
        dd.textContent = value;
        list.append(dt, dd);
      }
      const b = m.reference;
      if (node && b) {
        row(
          "Reference roll / pitch",
          fixed(b.roll_deg) + "° / " + fixed(b.pitch_deg) + "°",
        );
        row("Baseline " + b.revision, stamp(b.established_at));
        row(
          "Acquisition",
          b.samples +
            " samples · " +
            pct(b.coverage) +
            " · max deviation " +
            b.spread_deg.toFixed(2) +
            "°",
        );
        row(
          "Max RMS / peak",
          b.max_rms_g.toFixed(3) + " / " + b.max_peak_g.toFixed(3) + " g",
        );
      }
      if (node || m.inclination_deg != null) {
        row(
          "Relative inclination",
          m.inclination_deg != null
            ? m.inclination_deg.toFixed(2) + "°"
            : label(
                m.state !== "available"
                  ? m.state
                  : b
                    ? "awaiting next sample"
                    : m.baseline_state,
              ),
        );
        if (node && m.baseline_state && !b && m.state !== "available")
          row("Reference", label(m.baseline_state));
      }
      if (m.short && m.events && m.long && m.recent) {
        const w = m.short,
          events = m.events;
        if (b) {
          if (node)
            row(
              "Change · " + span(m.recent.motion.seconds),
              measure(m.recent.change_deg, "°", m.recent.orientation, 2, true),
            );
          for (const x of node ? [w, m.long] : [w])
            if (node || x.trend_deg_min != null)
              row(
                "Trend · " + span(x.motion.seconds),
                measure(x.trend_deg_min, "°/min", x.orientation, 2, true) +
                  (node ? " · " + pct(x.orientation.coverage) : ""),
              );
          if (node && m.recovery)
            row(
              "Deviation",
              label(m.recovery) +
                (m.persistence_s ? " · " + duration(m.persistence_s) : ""),
            );
        }
        if (!node && w.peak_g != null && m.inclination_deg == null)
          row(
            "Peak · " + span(w.motion.seconds),
            measure(w.peak_g, " g", w.motion, 3),
          );
        if (node || events.impacts != null)
          row(
            "Impacts · " + span(events.motion.seconds),
            measure(events.impacts, "", events.motion, 0),
          );
        if (m.active != null)
          row("Vibration", m.active ? "Active" : "Inactive");
        if (node) {
          row(
            "Starts · " + span(events.motion.seconds),
            measure(events.vibration_starts, "", events.motion, 0),
          );
          row(
            "Active · " + span(w.motion.seconds),
            measure(w.active_s, " s", w.motion, 1),
          );
          row(
            "Peak · " + span(w.motion.seconds),
            measure(w.peak_g, " g", w.motion, 3),
          );
          row(
            "Median RMS · " + span(w.motion.seconds),
            measure(w.median_rms_g, " g", w.motion, 3),
          );
        }
        for (const x of node
          ? [m.recent, w, events, m.long]
          : w.peak_g != null
            ? [w]
            : []) {
          const q = x.motion;
          row(
            "Motion · " + span(q.seconds),
            pct(q.coverage) +
              (node
                ? " · " + q.valid + " valid · " + q.invalid + " invalid"
                : ""),
          );
        }
      }
      for (const sensor of ["soil", "rain"] as const) {
        const v = e?.[sensor];
        if (!v || (!node && v.state !== "available")) continue;
        const soil = sensor === "soil";
        row(
          (soil ? "Relative soil moisture" : "Rain plate") +
            (v.profile.provisional ? " (provisional)" : ""),
          v.percent != null
            ? v.percent.toFixed(1) +
                "%" +
                (v.calibration_range?.clamped
                  ? " · " + rangeLabel(v.calibration_range.status)
                  : "")
            : (v.plate ?? label(v.state)),
        );
        if (v.continuous_s != null && v.plate === "Wet")
          row(
            "Continuous wetness",
            (v.lower_bound ? "≥ " : "") + duration(v.continuous_s),
          );
        for (const key of ["10m", "1h", "6h", "24h"] as const) {
          const p = v[key];
          if (!p || (!node && (!soil || key === "6h" || p.change_pp == null)))
            continue;
          row(
            (soil ? "Change" : "Confirmed wet") + " · " + key,
            (soil
              ? measure(p.change_pp, " pp", p.quality, 1, true)
              : p.wet_s != null
                ? duration(p.wet_s)
                : label(p.quality.state)) +
              (node ? " · " + pct(p.quality.coverage) : ""),
          );
        }
      }
      if (!list.childElementCount) section.remove();
    }
    if (group.childElementCount && node) {
      const heading = document.createElement("h2");
      heading.textContent = site.name;
      root.append(heading);
    }
    if (group.childElementCount) root.append(group);
  }
}
