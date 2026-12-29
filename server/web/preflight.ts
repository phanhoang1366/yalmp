import { escapeText as esc } from "./ui";
import { duration } from "./diagnostics";
import type { MemberCheck, Site, Sites } from "./assessment";
import type { View } from "./decision";

const reasons: Record<string, string> = {
  site_mismatch: "Publisher site label differs from this site",
  portable_motion: "Portable mode conflicts with stationary monitoring",
  motion_disabled:
    "Motion readings conflict with the reported accelerometer capability",
  soil_disabled:
    "Soil calibration configured but capability reported unsupported",
  rain_disabled:
    "Rain plate calibration configured but capability reported unsupported",
};

// The inventory table can be filtered, paginated or collapsed. The site
// report always represents all configured members, including unseen IDs.
function checks(site: Site, data?: Sites) {
  const issues: string[] = [];
  const ids: string[] = [];
  const missing: string[] = [];
  for (const { id } of site.nodes) {
    const c = data?.assessments[id]?.preflight;
    if (!c) continue;
    const messages: string[] = [];
    if (!c.discovered) {
      missing.push(id);
      messages.push("Never registered");
    } else {
      for (const problem of c.conflicts ?? [])
        messages.push(reasons[problem] ?? "Check publisher configuration");
      if (c.baseline === "required")
        messages.push("Inclination baseline required");
    }
    if (messages.length) {
      ids.push(id);
      issues.push(id + " · " + messages.join(" · "));
    }
  }
  const count = missing.length
    ? `${site.nodes.length - missing.length} of ${site.nodes.length} configured members discovered`
    : "";
  return { issues, ids, count, missing };
}
export function membership(site: Site, data?: Sites) {
  const { ids, count } = checks(site, data);
  if (!ids.length) return "";
  return `<small class="warn">${esc([count, "Check " + ids[0] + (ids.length > 1 ? " and " + (ids.length - 1) + " more" : "")].filter(Boolean).join(" · "))}</small>`;
}
export function siteCheck(site: Site, data?: Sites, v?: View) {
  if (!data) return "";
  const { issues, count, missing } = checks(site, data);
  const maintenance = data.summaries[site.id]?.maintenance ?? 0;
  const elevated = v && ["WATCH", "WARNING", "CRITICAL"].includes(v.state);
  const notes: string[] = [];
  if (missing.length) {
    notes.push("Check the configured node IDs or start the missing devices.");
    if (
      elevated &&
      missing.some((id) =>
        v.clearance_blocks?.some((reason) =>
          reason.startsWith("movement_incomplete:" + id + "/"),
        ),
      )
    )
      notes.push("Missing movement evidence blocks warning recovery.");
    notes.push(
      "Full maintenance and warning reset are unavailable until every member has registered.",
    );
  } else if (elevated && maintenance > 0 && maintenance < site.nodes.length) {
    notes.push(
      "Reset unavailable. Put every configured member in maintenance before resetting.",
    );
  }
  if (!issues.length && !notes.length) return "";
  return `<div class="membership">${issues.length ? `<strong>Check site configuration</strong>${count ? `<p>${esc(count)}</p>` : ""}<ul>${issues.map((x) => "<li>" + esc(x) + "</li>").join("")}</ul>` : ""}${notes.map((x) => "<p>" + esc(x) + "</p>").join("")}</div>`;
}

export function memberStatus(c: MemberCheck, at: number, connection?: string) {
  const states = {
    ready: "Assessment inputs ready",
    partial: "Some inputs unavailable",
    unavailable: "Inputs unavailable",
    no_inputs: "No assessment inputs identified",
    maintenance: "In maintenance",
    undiscovered: "Never registered",
  };
  const facts = [states[c.readiness]];
  if (c.last_received_at && connection !== "Reporting")
    facts.push(
      "Last received " + duration((at - c.last_received_at) / 1000) + " ago",
    );
  if (c.baseline === "required") facts.push("Inclination baseline required");
  if (c.baseline === "available") facts.push("Baseline available");
  if (c.capabilities?.accelerometer == null && "T" in c.inputs)
    facts.push("Accelerometer capability unreported");
  return facts.join(" · ");
}
