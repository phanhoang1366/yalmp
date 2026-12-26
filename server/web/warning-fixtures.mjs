// Synthetic API responses for browser tests. These are presentation examples,
// independent of the thresholds used to produce real laboratory measurements.
import { readFileSync } from "node:fs";
export const profile = JSON.parse(
  readFileSync(
    new URL("../deploy/warning.laboratory-v1.json", import.meta.url),
  ),
);
const station = "duo-s-01",
  soil = "probe-01";
const at = Date.UTC(2026, 11, 21, 8, 12, 10);
export function scenario() {
  const metric = (value, unit, score) => ({
    value,
    unit,
    score,
    available: true,
    quality: "good",
    coverage: 0.95,
    at,
    samples: 60,
  });
  const feature = (
    value,
    unit,
    score,
    weight,
    contribution,
    node = station,
  ) => ({
    ...metric(value, unit, score),
    weight,
    available_weight: weight,
    contribution,
    node,
  });
  const features = {
    T: { ...feature(3, "deg", 75, 0.35, 26.25), baseline_revision: 3 },
    D: feature(0.5, "deg/min", 60, 0.25, 15),
    S: {
      ...feature(76, "relative_percent", 70, 0.2, 14, soil),
      components: {
        level: {
          ...metric(76, "relative_percent", 70),
          component_weight: 0.14,
          component_contribution: 9.8,
        },
        trend: {
          ...metric(3.2, "pp/min", 70),
          component_weight: 0.06,
          component_contribution: 4.2,
        },
      },
      calibration: {
        version: 4,
        reference: "air_water",
        method: "linear",
        effective_at: "2026-01-01T00:00:00Z",
        provisional: true,
      },
    },
    R: feature(75, "wet_percent", 75, 0.1, 7.5, soil),
    V: feature(17.5, "active_percent", 17.5, 0.1, 1.75),
  };
  const assessment = {
    profile: "laboratory-v1",
    version: 1,
    site: "east",
    at,
    status: "complete",
    quality: "available",
    sai: 64.5,
    observed_contribution: 64.5,
    available_weight: 1,
    lower_bound: 64.5,
    upper_bound: 64.5,
    features,
    reasons: ["S:provisional_calibration"],
    contributing_nodes: [station, soil],
    disagreements: [],
    nodes: [
      {
        node: station,
        features: { T: features.T, D: features.D, V: features.V },
        connectivity: "Reporting",
      },
      {
        node: soil,
        features: { S: features.S, R: features.R },
        connectivity: "Reporting",
      },
    ],
  };
  const candidate = {
    rule: "score_warning",
    target: "WARNING",
    started_at: at - 14000,
    eligible_ms: 12000,
    required_ms: 15000,
    evidence: {
      [station + "/T"]: { at, seen: at + 40, eligible_ms: 12000, revision: 3 },
    },
  };
  const summary = {
    state: "available",
    eligible: 2,
    reporting: 2,
    maintenance: 0,
    disconnected: 0,
  };
  const east = {
    site: "east",
    name: "East embankment",
    state: "WATCH",
    mode: "shadow",
    last_rule: "inclination_watch",
    last_transition_id: 9,
    entered_at: at - 120000,
    time_in_state_ms: 120000,
    last_evidence_at: at,
    quality: "degraded",
    assessment_quality: "available",
    supported: true,
    summary,
    assessment,
    candidates: [candidate],
    movement: [
      {
        node: station,
        inclination_deg: 3,
        rate_deg_min: 0.5,
        recent_deg_min: 0.3,
        baseline_revision: 3,
      },
    ],
    active_overrides: ["inclination_warning:" + station],
    reasons: [],
    blocked: ["critical:score_below_threshold", "higher_candidate_active"],
    resets: [],
    clearance_blocks: [],
    clearance_score_ceiling: 64.5,
    minimum_observation_coverage: 0.8,
    clearance_coverage: 1,
    policy_digest: "current",
  };
  const west = {
    ...east,
    site: "west",
    name: "West cutting",
    state: "UNASSESSED",
    summary: {
      state: "unavailable",
      eligible: 1,
      reporting: 0,
      maintenance: 0,
      disconnected: 1,
    },
    supported: false,
    quality: "unavailable",
    assessment: {
      ...assessment,
      site: "west",
      features: {},
      nodes: [],
      status: "unavailable",
      available_weight: 0,
      sai: null,
      reasons: ["T:baseline_required"],
    },
    candidates: [],
    active_overrides: [],
    last_rule: "",
    entered_at: 0,
    last_evidence_at: 0,
    last_transition_id: 0,
    blocked: ["missing_T:baseline_required"],
    clearance_blocks: ["insufficient_evidence"],
  };
  const warnings = {
    profile,
    mode: "shadow",
    now: at + 200,
    evaluated_at: at,
    sites: { east, west },
    error: "",
    last_commit_at: at - 3000,
    last_sample_at: at - 5000,
    sample_interval_ms: 5000,
    retention_days: 30,
    sample_errors: 0,
  };
  const sites = {
    at,
    sites: [
      {
        id: "east",
        name: east.name,
        timezone: "Asia/Ho_Chi_Minh",
        nodes: [
          { id: station, role: "stationary" },
          { id: soil, role: "stationary" },
        ],
      },
      { id: "west", name: west.name, nodes: [{ id: "west-01" }] },
    ],
    summaries: { east: summary, west: west.summary },
    assessments: {
      [station]: {
        eligible: true,
        connectivity: "Reporting",
        contributing: true,
        movement: {
          state: "available",
          baseline_state: "available",
          inclination_deg: 3,
        },
      },
      [soil]: {
        eligible: true,
        connectivity: "Reporting",
        movement: { state: "unsupported" },
      },
      "west-01": {
        eligible: true,
        connectivity: "Disconnected",
        movement: { state: "stale" },
      },
    },
  };
  const historical = structuredClone(assessment);
  historical.profile = "old-scoring";
  historical.version = 3;
  const history = {
    site: "east",
    next_before: 9,
    events: [
      {
        id: 9,
        at: at - 120000,
        site: "east",
        policy_digest: "earlier",
        detail: {
          state: "WATCH",
          previous_state: "NORMAL",
          assessment: historical,
          mode: "shadow",
          profile: "old-warning",
          version: 2,
          scoring_profile: "old-scoring",
          scoring_version: 3,
          quality: "degraded",
          assessment_quality: "available",
          candidate: {
            ...candidate,
            started_at: at - 151000,
            evidence: {
              [station + "/T"]: {
                at: at - 120000,
                seen: at - 120000,
                eligible_ms: 30000,
              },
            },
            rule: "inclination_watch",
            target: "WATCH",
            required_ms: 30000,
            eligible_ms: 30000,
            node: station,
          },
          movement: structuredClone(east.movement),
        },
      },
    ],
    policies: {
      earlier: {
        warning: {
          ...profile,
          watch: { ...profile.watch, inclination_deg: 1.7 },
        },
      },
    },
  };
  return { east, west, candidate, warnings, sites, history };
}
export function recovering(east) {
  const v = awaiting(east),
    r = v.assessment;
  const phone = "iphone6s-01";
  r.nodes[1].features = structuredClone(r.nodes[1].features);
  Object.assign(r.features.T, {
    node: station,
    value: 1.13,
    score: 28.25,
    contribution: 9.8875,
  });
  Object.assign(r.features.D, { node: station, value: 0.01 });
  r.nodes[0].features = r.features;
  Object.assign(r, {
    sai: 9.8875,
    observed_contribution: 9.8875,
    lower_bound: 9.8875,
    upper_bound: 9.8875,
    contributing_nodes: [station],
  });
  return Object.assign(v, {
    state: "WARNING",
    quality: "degraded",
    last_rule: "recovery_confirmed",
    entered_at: at - 9000,
    time_in_state_ms: 9000,
    last_support_at: at - 9000,
    required_sources: { [phone + "/T"]: 3 },
    active_overrides: ["inclination_watch:" + station],
    movement: [
      ...v.movement,
      {
        ...v.movement[0],
        node: station,
        inclination_deg: 1.13,
        rate_deg_min: 0.01,
      },
    ],
    clearance_blocks: [],
    blocked: [
      "critical:score_below_threshold",
      "displacement_persists:" + station,
    ],
    clearance_score_ceiling: 9.8875,
    clearance_coverage: 1,
    recovery: {
      target: "WATCH",
      status: "blocked",
      required_ms: 180000,
      eligible_ms: 0,
      blockers: [
        {
          code: "displacement_persists",
          node: station,
          channel: "T",
          value: 1.13,
          unit: "deg",
          below: 0.8,
        },
      ],
    },
  });
}

export function delivery(at) {
  const motion = {
    node: station,
    stream: "MOT",
    count: 300,
    basis: "received_at",
    latest_ms: 2310,
    median_ms: 580,
    p95_ms: 1420,
    min_ms: -180,
    max_ms: 2310,
    late: 3,
    future: 0,
    limit_ms: 2000,
    timing_eligible_pct: 99,
    last_received_at: at - 50,
    last_eligible_receipt_at: at - 1060,
    latest_timing: "delayed",
    latest_receipt_to_commit_ms: 18,
  };
  return {
    at,
    from: at - 299999,
    window_ms: 300000,
    p95_min_samples: 20,
    future_limit_ms: 5000,
    streams: [
      motion,
      {
        ...motion,
        stream: "ENV",
        count: 10,
        p95_ms: null,
        latest_ms: -120,
        late: 0,
        limit_ms: 5000,
        latest_timing: "within_limits",
        timing_eligible_pct: 100,
      },
      {
        ...motion,
        node: "iphone6s-01",
        basis: "measured_at",
        latest_ms: 108,
        median_ms: 125,
        p95_ms: 260,
        max_ms: 430,
        late: 0,
        latest_timing: "within_limits",
        timing_eligible_pct: 100,
      },
    ],
  };
}
// Example with complete selected inputs and a second, under-observed mount.
// The two independent failures are possible together, not a live capture.
export function awaiting(east) {
  const v = structuredClone(east),
    r = v.assessment;
  const phone = "iphone6s-01";
  const f = r.features;
  Object.assign(f.T, {
    node: phone,
    value: 0.602,
    score: 13.06,
    contribution: 4.57,
    coverage: 0.851,
  });
  Object.assign(f.D, {
    node: phone,
    value: -0.01,
    score: 0,
    contribution: 0,
    coverage: 0.988,
  });
  Object.assign(f.S, { node: station, value: 0.1, score: 0, contribution: 0 });
  Object.assign(f.S.components.level, {
    value: 0.1,
    score: 0,
    component_contribution: 0,
    coverage: undefined,
  });
  Object.assign(f.S.components.trend, {
    value: -0.0001,
    score: 0,
    component_contribution: 0,
    coverage: 0.992,
  });
  Object.assign(f.R, {
    node: station,
    value: 0,
    score: 0,
    contribution: 0,
    coverage: 0.992,
  });
  Object.assign(f.V, { value: 0, score: 0, contribution: 0, coverage: 0.966 });
  Object.assign(r, {
    sai: 4.57,
    observed_contribution: 4.57,
    lower_bound: 4.57,
    upper_bound: 4.57,
    contributing_nodes: [station, phone],
    nodes: [
      {
        node: station,
        connectivity: "Reporting",
        features: {
          T: {
            ...f.T,
            node: station,
            available: false,
            value: null,
            contribution: null,
            quality: "insufficient_coverage",
            coverage: 0.781,
          },
          D: {
            ...f.D,
            node: station,
            available: false,
            value: null,
            contribution: null,
            quality: "tilt_unavailable",
          },
          V: f.V,
          S: f.S,
          R: f.R,
        },
      },
      {
        node: phone,
        connectivity: "Reporting",
        features: { T: f.T, D: f.D, V: f.V },
      },
    ],
  });
  const missing = [
    "movement_incomplete:duo-s-01/T",
    "movement_incomplete:duo-s-01/D",
  ];
  return Object.assign(v, {
    state: "UNASSESSED",
    last_transition_id: 0,
    last_rule: "",
    entered_at: 0,
    time_in_state_ms: 0,
    quality: "insufficient",
    supported: false,
    candidates: [],
    active_overrides: [],
    movement: [
      {
        ...v.movement[0],
        node: phone,
        inclination_deg: 0.602,
        rate_deg_min: -0.01,
      },
    ],
    blocked: [
      "watch:score_below_threshold",
      ...missing,
      "displacement_persists:" + phone,
    ],
    clearance_blocks: missing,
    clearance_score_ceiling: 4.57,
    reasons: ["assessment_insufficient", "awaiting_confirmation"],
  });
}
export function offlinePhone(v) {
  const r = v.assessment,
    [mount, phone] = r.nodes;
  phone.connectivity = "Disconnected";
  for (const k of ["T", "D", "V"])
    phone.features[k] = {
      ...phone.features[k],
      available: false,
      quality: "maintenance",
      coverage: undefined,
      value: null,
      score: null,
      contribution: null,
    };
  Object.assign(mount.features.T, {
    at: at - 1467,
    samples: 4,
    window_s: 5,
    eligible_ms: 3533,
    coverage: 0.7066,
  });
  Object.assign(mount.features.D, {
    at: at - 1467,
    samples: 59,
    window_s: 60,
    eligible_ms: 58500,
    coverage: 0.975,
  });
  for (const k of ["T", "D"]) {
    r.features[k] = {
      unit: r.features[k].unit,
      weight: r.features[k].weight,
      available: false,
      quality: "no_eligible_source",
      samples: 0,
      contribution: null,
      score: null,
      value: null,
    };
  }
  Object.assign(r, {
    status: "partial",
    quality: "degraded",
    sai: null,
    observed_contribution: 0,
    available_weight: 0.4,
    lower_bound: 0,
    upper_bound: 60,
    contributing_nodes: [station],
  });
  v.summary = { state: "degraded", eligible: 1, reporting: 1, maintenance: 1 };
  v.assessment_quality = "degraded";
  v.movement = [];
  v.clearance_blocks = [
    "movement_incomplete:duo-s-01/T",
    "movement_incomplete:duo-s-01/D",
    "movement_incomplete:iphone6s-01/T",
    "movement_incomplete:iphone6s-01/D",
    "movement_incomplete:iphone6s-01/V",
    "missing_T:no_eligible_source",
    "missing_D:no_eligible_source",
    "insufficient_evidence",
    "maintenance_active",
  ];
  v.blocked = [...v.clearance_blocks, "release_score_not_met"];
  v.clearance_coverage = 0.4;
  v.clearance_score_ceiling = 60;
  return mount.features.T;
}

export function partial(east) {
  const r = east.assessment;
  Object.assign(r, {
    sai: null,
    status: "partial",
    observed_contribution: 33,
    lower_bound: 33,
    upper_bound: 63,
    available_weight: 0.7,
    quality: "degraded",
    reasons: ["S:unsupported", "R:unsupported"],
  });
  east.summary.state = "degraded";
  east.summary.missing_environment = true;
  east.clearance_score_ceiling = 63;
  east.clearance_coverage = 0.7;
  east.movement[0].rate_deg_min = 0.1;
  east.candidates = [
    {
      ...east.candidates[0],
      rule: "inclination_warning",
      node: station,
      required_ms: 10000,
      eligible_ms: 8000,
    },
  ];
  for (const [key, points, score, value] of [
    ["T", 26.25, 75, 3],
    ["D", 3.75, 15, 0.1],
    ["V", 3, 30, 30],
  ])
    Object.assign(r.features[key], { score, value, contribution: points });
  for (const key of ["R", "S"])
    Object.assign(r.features[key], {
      available: false,
      quality: "unsupported",
      coverage: undefined,
      samples: 0,
      value: null,
      score: null,
      node: undefined,
      components: undefined,
      calibration: undefined,
      contribution: null,
      available_weight: 0,
    });
  r.features.S.components = {
    level: { ...r.features.S, component_weight: 0.14 },
    trend: { ...r.features.S, unit: "pp/min", component_weight: 0.06 },
  };
}
export function trace(q) {
  const site = q.get("site"),
    from = Number(q.get("from")),
    to = Number(q.get("to"));
  const data = {
    site,
    from,
    to,
    interval_ms: 5000,
    samples: [],
    policies: ["old", "current"],
    transitions: [],
    truncated: false,
  };
  if (site !== "east") return data;
  data.transitions = [
    {
      id: 5,
      state: "NORMAL",
      previous_state: "UNASSESSED",
      at: at - 1200000,
      rule: "initial_normal",
    },
    {
      id: 9,
      state: "WATCH",
      previous_state: "NORMAL",
      at: at - 120000,
      rule: "inclination_watch",
    },
  ];
  for (
    let t = Math.max(at - 86400000, Math.ceil(from / 5000) * 5000);
    t <= to;
    t += 5000
  ) {
    const i = (at - t) / 5000,
      part = i >= 27 && i < 51,
      missing = i >= 60 && i <= 69;
    const v = Math.min(
      95,
      Math.max(
        6,
        18 +
          Math.sin(i / 7) * 4 +
          Math.cos(i / 4) * 2 +
          (i < 60 ? 40 * (1 - i / 60) : 0),
      ),
    );
    data.samples.push([
      t,
      missing || part ? null : v,
      missing ? 0 : part ? v - 7 : v,
      missing ? 0 : part ? 0.7 : 1,
      missing ? "unavailable" : part ? "degraded" : "good",
      missing ? "unavailable" : "available",
      i > 120 ? 0 : 1,
    ]);
  }
  return data;
}
