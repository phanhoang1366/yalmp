import { get, el, paint, fixed, escapeText as esc } from "./ui";
import { type Sites, type Site, siteReason, renderSites } from "./assessment";
import { local, siteClock } from "./time";
import { Timeline } from "./timeline";
import { WarningReset } from "./warning-reset";
import { membership, memberStatus, siteCheck } from "./preflight";
import {
  type View,
  type Warnings,
  counts,
  score,
  candidates,
  progress,
  candidateLabel,
  decision,
  contributions,
  level,
  explain,
  names,
  mainReason,
  modeLabel,
  observationStatus,
} from "./decision";
import type { Station } from "./main";
import { notice } from "./notifications";
import { experimentLive } from "./experiments";

const choice = el("siteChoice") as HTMLSelectElement;
const siteLink = (id: string) => "#site/" + encodeURIComponent(id);
function checkedView(data: Warnings | undefined, id: string) {
  return data && Object.prototype.hasOwnProperty.call(data.sites, id)
    ? data.sites[id]
    : undefined;
}
function nodeDetails(
  site: Site,
  v: View | undefined,
  data: Sites | undefined,
  nodes: Station[],
  stale: boolean,
) {
  const r = v?.assessment;
  const clock = siteClock(site.timezone);
  const disagreements = (r?.disagreements ?? [])
    .map(
      (d) =>
        `<p class="warn">${esc(names[d.feature])} disagreement · ${esc(d.comparison_group)} · ${esc(d.low_node)} and ${esc(d.high_node)} differ by ${d.points.toFixed(1)} score points.</p>`,
    )
    .join("");
  const details = site.nodes
    .map((member) => {
      const id = member.id,
        station = nodes.find((n) => n.node === id),
        assessment = data?.assessments[id],
        node = r?.nodes?.find((n) => n.node === id);
      const selected = Object.entries(r?.features ?? {})
        .filter(([, f]) => f.node === id && f.contribution != null)
        .map(([k]) => names[k]);
      const check = assessment?.preflight;
      if (check && !check.discovered) {
        return `<div class="member"><div>${esc(id)}<small>Configured · Never registered${stale ? " · Last snapshot" : ""}</small></div><span>${esc(member.role ?? "")}</span></div>`;
      }
      const caps = Object.entries(
        (check ? check.capabilities : station?.meta?.capabilities) ?? {},
      ).map(([k, on]) => k.replaceAll("_", " ") + (on ? "" : " (unsupported)"));
      const reference = assessment?.movement.baseline_state;
      const values = document.createElement("div");
      if (data && assessment) renderSites(values, data, id, clock.stamp);
      const status = [
        assessment?.connectivity ??
          node?.connectivity ??
          station?.state ??
          "Unknown",
        check && data
          ? memberStatus(check, data.at, assessment?.connectivity)
          : station?.maintenance
            ? "In maintenance"
            : "",
        check
          ? ""
          : reference === "available"
            ? "Baseline available"
            : reference
              ? explain(reference)
              : "",
      ]
        .filter(Boolean)
        .join(" · ");
      const reasons = Object.entries(node?.features ?? {})
        .filter(
          ([k, f]) =>
            !check || k in check.inputs || f.quality !== "unsupported",
        )
        .map(([k, f]) => {
          // The site and warning endpoints refresh independently. Only
          // qualify a feature with preflight evidence from the same tick.
          const quality = data?.at === r?.at ? check?.inputs[k] : undefined;
          const observation =
            quality && quality !== f.quality ? { ...f, quality } : f;
          const details = [
            names[k],
            observationStatus(observation, v?.minimum_observation_coverage) ||
              "Available",
            f.window_s && f.samples + " samples in " + f.window_s + " s",
            f.eligible_ms != null && f.eligible_ms / 1000 + " s observed",
            f.at && clock.stamp(f.at),
            f.at && r && (r.at - f.at) / 1000 + " s before evaluation",
          ];
          return `<li>${esc(details.filter(Boolean).join(" · "))}</li>`;
        })
        .join("");
      return `<div class="member"><div><a href="#node/${encodeURIComponent(id)}">${esc(id)}</a>
  <small>${esc(status)}${stale ? " · Last snapshot" : ""}</small></div>
  <details data-key="member-${esc(id)}"><summary>${selected.length ? "Selected for " + esc(selected.join(", ")) : "No selected score contribution"}</summary>
  <div>${esc([member.role, member.comparison_group].filter(Boolean).join(" · "))}</div>
  ${check ? `<small>${esc([check.deployment_mode && "Published mode · " + check.deployment_mode, check.published_site && "Publisher site · " + check.published_site].filter(Boolean).join(" · "))}</small>` : ""}
  <small>${esc(caps.length ? caps.join(" · ") : "Capabilities unreported")}</small>
  <ul>${reasons}</ul>${values.innerHTML}</details></div>`;
    })
    .join("");
  return disagreements + details;
}
function overview(
  data: Sites | undefined,
  w: Warnings | undefined,
  stale: string,
) {
  const root = el("sites");
  if (!data && !w) {
    paint(root, stale ? esc(stale) : "");
    return;
  }
  const sites =
    data?.sites ??
    Object.values(w!.sites).map((v) => ({
      id: v.site,
      name: v.name,
      nodes: [],
    }));
  if (!sites.length) {
    paint(root, "");
    return;
  }
  const rows = sites.map((s) => {
    const v = checkedView(w, s.id),
      summary = v?.summary ?? data?.summaries[s.id];
    const c = !stale && v ? candidates(v)[0] : undefined;
    const fallback = !v && data ? siteReason(data, s) : "";
    const first =
      !v && data
        ? s.nodes.find(
            (n) =>
              data.assessments[n.id]?.contributing &&
              data.assessments[n.id].movement.inclination_deg != null,
          )
        : undefined;
    const selected = v?.assessment.features?.T;
    const measurement = first
      ? data?.assessments[first.id].movement.inclination_deg
      : selected?.available && v?.assessment.status !== "unavailable"
        ? selected.value
        : null;
    const source = first?.id ?? selected?.node;
    const title = v
      ? level(v.state, !!stale || !v.supported)
      : "Warning unavailable";
    const note = stale || (v && w ? mainReason(v, w.profile, true) : fallback);
    const showAngle =
      source && measurement != null && !stale && !note.includes(source);
    return `<div class="siteRow">
  <div><h3><a href="${siteLink(s.id)}">${esc(s.name)}</a></h3><small>${esc(counts(summary))}${stale ? " · Last snapshot" : ""}</small>${membership(s, data)}</div>
  <div>${title}${note ? `<small>${esc(note)}</small>` : ""}${c ? `<small>${esc(candidateLabel(c))} · ${progress(c)}</small>` : ""}</div>
  <div>${score(!stale ? v?.assessment : undefined)}${showAngle ? `<small>${esc(source)} · ${fixed(measurement)}°</small>` : ""}</div>
  <div><a href="${siteLink(s.id)}" aria-label="View assessment for ${esc(s.name)}">View assessment →</a></div></div>`;
  });
  paint(
    root,
    `<h2>Site conditions</h2><small>${notice(w?.notification_mode)}</small>${rows.join("")}`,
  );
}
function system(w: Warnings | undefined, error: string, sites?: Sites) {
  const root = el("engine");
  if (!w) {
    root.textContent = error || "Checking evaluator…";
    return;
  }
  const list = Object.values(w.sites),
    p = w.profile;
  const last = (t: number) => (t ? local(t) : "None this session");
  const items: Record<string, string | number> = {
    Evaluator: list.length
      ? modeLabel(w.mode)
      : "Inactive · no configured sites",
    "Monitored sites": list.length,
    "Watch or higher, including retained states": list.filter((s) =>
      ["WATCH", "WARNING", "CRITICAL"].includes(s.state),
    ).length,
    "Warning profile": p.id + " v" + p.version,
    "Scoring profile": p.scoring_profile + " v" + p.scoring_version,
    "Evaluation cadence": p.interval_ms + " ms",
    "Last successful evaluation": last(w.evaluated_at),
    "Last committed state or checkpoint": last(w.last_commit_at),
    "Sample cadence and retention":
      w.sample_interval_ms / 1000 + " s · " + w.retention_days + " days",
    "Last history sample": last(w.last_sample_at),
    "Failed or skipped history batches": w.sample_errors,
  };
  paint(
    root,
    (error ? `<p class="warn">${esc(error)}</p>` : "") +
      "<dl>" +
      Object.entries(items)
        .map(([k, v]) => `<dt>${k}</dt><dd>${esc(v)}</dd>`)
        .join("") +
      "</dl>" +
      (sites?.sites
        .map((s) => {
          const problem = membership(s, sites);
          return problem
            ? `<p><a href="${siteLink(s.id)}">${esc(s.name)}</a>${problem}</p>`
            : "";
        })
        .join("") ?? ""),
  );
}

// The evaluator owns all clocks. A browser timeout can only invalidate a
// display. It can never add evidence time or change a confirmed level.
export class WarningDashboard {
  private timeline = new Timeline();
  private reset = new WarningReset(() => void this.refresh());
  private view = "";
  private data?: Warnings;
  private sites?: Sites;
  private nodes: Station[] = [];
  private failed = false;
  private error = "";
  private expiry = 0;
  private validUntil = 0;
  private timer = 0;
  private busy = false;
  private selected = "";
  private expired = false;
  private previousID = "";
  constructor() {
    choice.onchange = () => {
      location.hash = siteLink(choice.value);
    };
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden) {
        this.expired = performance.now() >= this.validUntil;
        this.draw();
        void this.refresh();
      }
    });
  }
  update(
    view: string,
    sites: Sites | undefined,
    nodes: Station[],
    failed: boolean,
  ) {
    const changed = this.view !== view;
    if (!this.sites || !sites || !(sites.at < this.sites.at))
      this.sites = sites;
    this.nodes = nodes;
    this.failed = failed;
    this.view = view;
    if (changed && view !== "site") {
      this.timeline.update("", undefined, 0);
      this.reset.update();
    }
    this.draw();
    if (changed) void this.refresh();
  }
  private async refresh() {
    clearTimeout(this.timer);
    if (this.busy || this.view === "node") return;
    this.busy = true;
    const sent = performance.now();
    try {
      const snapshot = await get<Warnings>("warnings", 4000);
      if (!snapshot.sites || !snapshot.profile) throw Error();
      if (this.data && snapshot.evaluated_at < this.data.evaluated_at) {
        // Never roll a decision back to an older API snapshot, even on
        // restart. Invalidate progress until the evaluator catches up.
        this.error = snapshot.error
          ? explain(snapshot.error)
          : "Evaluation is outdated.";
        this.draw();
        return;
      }
      this.data = snapshot;
      this.error = snapshot.error ? explain(snapshot.error) : "";
      const remaining =
        snapshot.profile.max_stall_ms -
        (snapshot.now - snapshot.evaluated_at) -
        (performance.now() - sent);
      this.expired = remaining <= 0 && !!snapshot.evaluated_at;
      this.validUntil = performance.now() + remaining;
      clearTimeout(this.expiry);
      if (remaining > 0)
        this.expiry = window.setTimeout(() => {
          this.expired = true;
          this.draw();
        }, remaining);
    } catch {
      this.error = "Warning updates unavailable. Last state may be outdated.";
    } finally {
      this.busy = false;
      const cadence = this.view === "site" ? 1000 : 1800;
      const untilExpiry = this.validUntil - performance.now() - 100;
      this.timer = window.setTimeout(
        () => this.refresh(),
        document.hidden
          ? 30000
          : untilExpiry > 0
            ? Math.max(500, Math.min(untilExpiry, cadence))
            : cadence,
      );
    }
    this.draw();
  }
  private draw() {
    const data = this.data;
    const stale =
      this.error ||
      (this.failed
        ? "Server unavailable. Last state may be outdated."
        : this.expired
          ? "Evaluation is outdated."
          : "");
    if (this.view === "experiments") {
      experimentLive(data, stale);
      return;
    }
    if (this.view === "system") {
      system(data, stale, this.sites);
      return;
    }
    if (this.view === "overview") {
      overview(this.sites, data, stale);
      return;
    }
    if (this.view !== "site") return;
    const list: Site[] =
      this.sites?.sites ??
      Object.values(data?.sites ?? {}).map((v) => ({
        id: v.site,
        name: v.name,
        nodes: v.assessment.nodes?.map((n) => ({ id: n.node })) ?? [],
      }));
    const target = location.hash.split("/")[1] || this.selected;
    const site = list.find((s) => s.id === target) ?? list[0];
    const notice = el("siteNotice");
    const menu = list
      .map((s) => `<option value="${esc(s.id)}">${esc(s.name)}</option>`)
      .join("");
    paint(choice, menu);
    choice.disabled = !site;
    el("siteContent").hidden = !site;
    if (!site) {
      this.reset.update();
      this.timeline.update("", undefined, 0);
      notice.textContent =
        stale ||
        (data || this.sites
          ? "No sites configured."
          : "Loading site assessment…");
      return;
    }
    this.selected = site.id;
    choice.value = site.id;
    const v = checkedView(data, site.id);
    const status =
      stale ||
      (!v
        ? data
          ? "No warning snapshot for this site."
          : "Loading warning evaluation…"
        : "");
    const fallback =
      target && target !== site.id
        ? "Selected site unavailable. Showing " + site.name + "."
        : "";
    notice.textContent = [fallback, v ? "" : status].filter(Boolean).join(" ");
    this.reset.update(status || fallback ? undefined : v, data?.reset_tokens);
    paint(
      el("sitePreflight"),
      siteCheck(site, this.sites, status ? undefined : v),
    );
    if (!location.hash.split("/")[1])
      history.replaceState(null, "", siteLink(site.id));
    if (this.previousID !== site.id) {
      for (const id of ["decision", "contributions", "members"])
        paint(el(id), "");
      this.previousID = site.id;
    }
    const clock = siteClock(site.timezone);
    const live = v && data?.evaluated_at && v.assessment?.features;
    paint(
      el("decision"),
      v && data
        ? decision(v, data, clock, status)
        : `<h2>${esc(site.name)}</h2>${esc(this.sites ? siteReason(this.sites, site) : "")}`,
    );
    paint(
      el("contributions"),
      v && live
        ? `<h2>${status ? "Last recorded measurements" : "Score contributions"}</h2><small title="${esc(clock.stamp(v.assessment.at))}">Evaluated ${esc(status ? clock.stamp(v.assessment.at) : clock.time(v.assessment.at))}</small>${contributions(v.assessment, clock, v.minimum_observation_coverage)}`
        : "",
    );
    paint(
      el("members"),
      nodeDetails(site, v, this.sites, this.nodes, !!status),
    );
    this.timeline.update(
      site.id,
      site.timezone,
      data?.now ?? this.sites?.at ?? 0,
      v?.last_transition_id,
    );
  }
}
