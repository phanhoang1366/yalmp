import { local, siteClock } from "./time";
import { escapeText as esc, table } from "./ui";

type Stream = {
  node: string;
  stream: "MOT" | "ENV";
  basis: string;
  limit_ms: number;
  count: number;
  late: number;
  future: number;
  invalid_timestamp: number;
  duplicates: number;
  repeated: number;
  out_of_order: number;
  suspect_clock: number;
  truncated: boolean;
  latest_ms: number | null;
  min_ms: number | null;
  max_ms: number | null;
  median_ms: number | null;
  p95_ms: number | null;
  latest_receipt_to_commit_ms: number | null;
  timing_eligible_pct: number | null;
  last_received_at?: number;
  last_eligible_receipt_at?: number;
  latest_timing?: string;
};
export type Delivery = {
  from: number;
  at: number;
  window_ms: number;
  future_limit_ms: number;
  p95_min_samples: number;
  truncated: boolean;
  streams: Stream[];
};

const clock = siteClock();
const delay = (ms: number | null) =>
  ms == null ? "—" : Math.abs(ms) < 1000 ? ms + " ms" : ms / 1000 + " s";
const period = (d: Delivery) =>
  `${clock.time(d.from)} – ${clock.time(d.at)} · ${d.at - d.from + 1 < d.window_ms ? "Since collector restart" : "Last " + d.window_ms / 60000 + " min"}`;
const counts = (s: Stream) =>
  [
    s.future && s.future + " too far ahead",
    s.invalid_timestamp &&
      s.invalid_timestamp + " invalid or missing timestamps",
    s.duplicates && s.duplicates + " duplicates",
    s.repeated && s.repeated + " repeated captures",
    s.out_of_order && s.out_of_order + " older acquisition ticks",
    s.suspect_clock && s.suspect_clock + " inconsistent timestamps",
    s.truncated && "Sample limit reached",
  ]
    .filter(Boolean)
    .join(" · ");
const fraction = (s: Stream) =>
  s.timing_eligible_pct == null
    ? "—"
    : Number(s.timing_eligible_pct.toFixed(1)) + "%";

export function deliveryTable(d?: Delivery) {
  if (!d) return "Delivery timing unavailable.";
  const heading = `<small>${esc(period(d))}${d.truncated ? " · Stream limit reached" : ""}</small>`;
  if (!d.streams.length)
    return (
      heading + "<p>No motion or environmental observations in this period.</p>"
    );
  const rows = d.streams.map((s) => {
    const late = s.count ? s.late + " / " + s.count : "—";
    const flags = counts(s);
    return [
      `<a href="#node/${encodeURIComponent(s.node)}">${esc(s.node)}</a>`,
      esc(s.stream),
      delay(s.latest_ms),
      delay(s.median_ms),
      delay(s.p95_ms),
      delay(s.max_ms),
      (s.late ? `<span class="warn">${late}</span>` : late) +
        (flags ? `<small>${esc(flags)}</small>` : ""),
    ];
  });
  return (
    heading +
    table(
      ["Node", "Stream", "Latest", "Median", "P95", "Max", "Late / total"],
      rows,
      "",
    ) +
    `<details data-key="delivery"><summary>Timing limits and calculation</summary>
    <p>Apparent delivery delay compares the publisher timestamp with server MQTT receipt. Buffering and clock differences affect it. A negative value means the publisher timestamp is ahead.</p>
    <p>P95 is the delay at or below which 95% of observations arrived. It needs at least ${d.p95_min_samples} observations. Duplicates, repeated captures and invalid timestamps are counted separately.</p>
    <p>Timing requires delay within the stream limit and a timestamp no more than ${delay(d.future_limit_ms)} ahead. Sensor validity, coverage and individual ENV channel ages can still exclude readings. Commit time includes waiting in the server queue.</p>
    ${table(
      [
        "Node",
        "Stream",
        "Source time",
        "Limit",
        "Min",
        "Within limits",
        "Last receipt to commit",
      ],
      d.streams.map((s) => [
        esc(s.node),
        esc(s.stream),
        esc(s.basis),
        delay(s.limit_ms),
        delay(s.min_ms),
        fraction(s),
        delay(s.latest_receipt_to_commit_ms),
      ]),
      "",
    )}</details>`
  );
}

export function deliveryRows(d: Delivery, node: string): [string, string][] {
  const rows: [string, string][] = [["Period", period(d)]];
  for (const s of d.streams.filter((x) => x.node === node)) {
    const name = s.stream === "MOT" ? "Motion" : "Environment";
    if (s.count) {
      const note =
        s.latest_timing === "delayed"
          ? "The latest observation exceeded the delivery limit. It remains in history and cannot count as live evidence."
          : s.latest_timing === "future_skew"
            ? "The latest timestamp was too far ahead for live assessment."
            : "";
      rows.push(
        [
          name + " delay",
          `${delay(s.latest_ms)} · ${delay(s.limit_ms)} limit${note ? " · " + note : ""}`,
        ],
        [
          name + " timing",
          `${s.late} of ${s.count} late · ${fraction(s)} within timing limits`,
        ],
        ["Last received", local(s.last_received_at!)],
        [
          "Last within timing limits",
          s.last_eligible_receipt_at
            ? local(s.last_eligible_receipt_at)
            : "None in this period",
        ],
        ["Receipt to commit", delay(s.latest_receipt_to_commit_ms)],
      );
    }
    const flags = counts(s);
    if (flags) rows.push([name + " diagnostics", flags]);
  }
  if (rows.length === 1) rows.push(["Observations", "None in this period"]);
  return rows;
}
