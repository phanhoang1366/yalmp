import { local } from "./time";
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
  continuous_s?: number;
  lower_bound?: boolean;
} & Partial<Record<"10m" | "1h" | "6h" | "24h", Period>>;
export type Sites = {
  sites: { name: string; nodes: { id: string }[] }[];
  assessments: Record<
    string,
    { movement: Motion; environment?: { soil?: Sensor; rain?: Sensor } }
  >;
};
const label = (v: string) => v.replaceAll("_", " ");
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
  return n == null
    ? label(q.state)
    : (signed && n > 0 ? "+" : "") + n.toFixed(precision) + unit;
}
export function renderSites(root: HTMLElement, data?: Sites, node?: string) {
  root.replaceChildren();
  if (!data) {
    if (!node) root.textContent = "Site measurements unavailable.";
    return;
  }
  for (const site of data.sites) {
    const group = document.createElement("div");
    group.className = "assessments";
    for (const { id } of site.nodes) {
      if (node && node !== id) continue;
      const { movement: m, environment: e } = data.assessments[id];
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
          b.roll_deg.toFixed(2) + "° / " + b.pitch_deg.toFixed(2) + "°",
        );
        row("Baseline " + b.revision, local(b.established_at));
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
      if (m.state !== "unsupported" || !e) {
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
        for (const x of node ? [m.recent, w, events, m.long] : [w]) {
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
        if (!v) continue;
        const soil = sensor === "soil";
        row(
          (soil ? "Relative soil moisture" : "Rain plate") +
            (v.profile.provisional ? " (provisional)" : ""),
          v.percent != null
            ? v.percent.toFixed(1) + "%"
            : (v.plate ?? label(v.state)),
        );
        if (v.continuous_s != null && v.plate === "Wet")
          row(
            "Continuous wetness",
            (v.lower_bound ? "≥ " : "") + duration(v.continuous_s),
          );
        for (const key of ["10m", "1h", "6h", "24h"] as const) {
          const p = v[key];
          if (!p || (!node && (!soil || key === "6h"))) continue;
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
    }
    if (group.childElementCount) {
      const heading = document.createElement("h2");
      heading.textContent = site.name;
      root.append(heading, group);
    }
  }
}
