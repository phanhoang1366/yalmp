import {
  el,
  get,
  paint,
  escapeText as esc,
  table,
  fixed,
  rangeLabel,
} from "./ui";
import { siteClock } from "./time";
import { showResults } from "./results";
import type { Station } from "./main";
import type { Sites } from "./assessment";
import {
  level,
  candidates,
  candidateLabel,
  progress,
  explain,
  type Warnings,
} from "./decision";
import {
  startForm,
  configure,
  runHeader,
  runControls,
  review,
  timeline,
  geometry,
  tick,
  pages,
  type Plan,
  type Summary,
  type Detail,
} from "./recorder";

const path = "experiments";
const picker = el("expSite") as HTMLSelectElement;
const controls = el("expControls") as HTMLFieldSetElement;
const notice = el("expNotice");
const problem = el("expProblem");
type Catalog = { templates: Plan[]; can_record: boolean };
type List = {
  experiments: Summary[];
  running_id?: number;
  next_before?: number;
};
let sites: Sites | undefined,
  nodes: Station[] = [],
  catalog: Catalog | undefined;
let warnings: Warnings | undefined,
  stale = "",
  route = "",
  before = 0,
  serial = 0;
let detail: Detail | undefined,
  busy = false,
  offline = false,
  valid = false;
let clockHandle = 0;
function reset() {
  showResults();
  serial++;
  before = 0;
  detail = undefined;
  valid = false;
  clearInterval(clockHandle);
  for (const id of [
    "expIntro",
    "expLive",
    "expControls",
    "expReview",
    "expList",
  ])
    paint(el(id), "");
  notice.textContent = problem.textContent = "";
}
function lock() {
  controls.disabled = busy || !valid || offline;
  picker.disabled = busy;
}
picker.onchange = () => {
  reset();
  void refresh();
};

export function updateExperiments(
  view: string,
  data: Sites | undefined,
  list: Station[],
  failed: boolean,
) {
  const next = view === path ? location.hash : "";
  if (!next && !route) return;
  const changed = next !== route;
  route = next;
  if (changed) reset();
  if (!route) return;
  nodes = list;
  offline = failed;
  if (data) sites = data;
  const current = picker.value;
  const options =
    (sites?.sites ?? [])
      .map((s) => `<option value="${esc(s.id)}">${esc(s.name)}</option>`)
      .join("") + '<option value="">All sites · history</option>';
  if (picker.dataset.options !== options) {
    const restore =
      picker.dataset.options &&
      (current === "" || sites?.sites.some((s) => s.id === current));
    picker.dataset.options = options;
    picker.innerHTML = options;
    if (restore && current) picker.value = current;
  }
  lock();
  if (!busy) void refresh();
}

async function refresh() {
  const request = ++serial;
  const id = route.split("/")[1];
  el("expPicker").hidden = !!id;
  el("expBack").hidden = !id;
  lock();
  try {
    if (id) {
      if (!/^[1-9]\d*$/.test(id)) throw Error();
      const d = await get<Detail>(
        path + "/" + id + "?limit=25" + (before ? "&before=" + before : ""),
      );
      if (request !== serial) return;
      detail = d;
      const r = d.experiment;
      if (sites?.sites.some((s) => s.id === r.site)) picker.value = r.site;
      paint(el("expIntro"), runHeader(r));
      paint(
        controls,
        r.ended_at
          ? d.can_record
            ? `<details data-key="clarify-${r.id}"><summary>Add retrospective clarification</summary>
          <form id="expClarify"><label>Clarification<textarea name="notes" maxlength="1000" required rows="2"></textarea></label>
          <small>Saved with the current time. Original entries and calculations stay unchanged.</small>
          <button>Append note</button></form></details>`
            : ""
          : d.can_record
            ? runControls(r)
            : "<p>Read only. An administrator can record actions.</p>",
      );
      geometry(r);
      paint(el("expReview"), review(d));
      showResults(r.ended_at ? r.id : undefined);
      paint(el("expList"), timeline(d, before));
      clearInterval(clockHandle);
      if (!r.ended_at) {
        const checked = performance.now();
        const update = () => tick(r, d.now + performance.now() - checked);
        update();
        clockHandle = window.setInterval(update, 500);
      }
    } else {
      const site = picker.value;
      const [c, list] = await Promise.all([
        get<Catalog>(path + "/templates"),
        get<List>(
          path +
            "?site=" +
            encodeURIComponent(site) +
            (before ? "&before=" + before : ""),
        ),
      ]);
      if (request !== serial) return;
      catalog = c;
      const s = sites?.sites.find((s) => s.id === site);
      const active = list.running_id;
      paint(
        el("expIntro"),
        active
          ? `<p><a href="#experiments/${active}">Open running experiment →</a></p>`
          : !s
            ? !sites?.sites.length
              ? "<p>No monitoring sites available. Recorded experiments remain accessible below.</p>"
              : ""
            : c.can_record
              ? "<h2>New experiment</h2>"
              : "<p>Read only. An administrator can start an experiment.</p>",
      );
      paint(
        controls,
        s && c.can_record && !active ? startForm(c.templates, s) : "",
      );
      const form = document.getElementById("expStart");
      if (form && !form.dataset.ready) {
        form.dataset.ready = "1";
        configure(c.templates[0]);
      }
      paint(
        el("expList"),
        "<h2>Recorded experiments</h2>" +
          table(
            ["Name", "Site", "Template", "Started", "Status"],
            list.experiments.map((r) => [
              `<a href="#experiments/${r.id}">${esc(r.name)}</a>`,
              esc(r.site),
              esc(r.template),
              esc(
                siteClock(
                  sites?.sites.find((x) => x.id === r.site)?.timezone,
                ).stamp(r.started_at),
              ),
              esc(r.status),
            ]),
            "No experiments recorded.",
          ) +
          pages(before, list.next_before),
      );
    }
    valid = true;
    lock();
    problem.textContent = "";
    live();
  } catch {
    if (request !== serial) return;
    valid = false;
    problem.textContent =
      "Cannot refresh the recorder. Check the connection and run ID. Retrying…";
  } finally {
    lock();
  }
}

export function experimentLive(w: Warnings | undefined, error: string) {
  warnings = w;
  stale = error;
  live();
}
function live() {
  const r = detail?.experiment;
  const site = r?.site ?? picker.value;
  if (!route || r?.ended_at || !site || (!r && route.includes("/"))) {
    paint(el("expLive"), "");
    return;
  }
  const form = document.getElementById("expStart") as HTMLFormElement | null;
  const ids =
    r?.nodes ??
    (form
      ? new FormData(form).getAll("nodes").map(String)
      : (sites?.sites.find((s) => s.id === site)?.nodes.map((n) => n.id) ??
        []));
  const v =
    warnings?.sites &&
    Object.prototype.hasOwnProperty.call(warnings.sites, site)
      ? warnings.sites[site]
      : undefined;
  const clock = siteClock(
    r?.context.timezone ?? sites?.sites.find((s) => s.id === site)?.timezone,
  );
  const c = v && !stale ? candidates(v)[0] : undefined;
  const intro =
    offline || stale || !v
      ? "Current warning unavailable"
      : `${level(v.state, !v.supported)} · ${v.assessment?.status === "complete" && v.assessment.sai != null ? "SAI " + fixed(v.assessment.sai, 1) + " / 100" : v.assessment?.status === "partial" ? fixed(v.assessment.observed_contribution, 1) + " observed points · Incomplete inputs" : "Incomplete scoring inputs"}${c ? " · " + esc(candidateLabel(c)) + " · " + progress(c) : ""}`;
  const kind = r?.template ?? String(form?.querySelector("select")?.value);
  const movement = [
    "EXP-01",
    "EXP-02",
    "EXP-03",
    "EXP-04",
    "EXP-06",
    "EXP-07",
    "CUSTOM",
  ].includes(kind);
  const environment =
    !movement || ["EXP-06", "EXP-07", "CUSTOM"].includes(kind);
  const rows = ids.map((id) => {
    const n = nodes.find((x) => x.node === id),
      a = sites?.assessments[id],
      m = a?.movement;
    const motion = n?.latest.MOT,
      env = n?.latest.ENV;
    const status = [
      n?.state ?? "No telemetry",
      n?.maintenance && "Maintenance",
      m?.baseline_state === "baseline_required" && "Baseline required",
      (env?.derived?.soil_relative_percent?.profile?.provisional ||
        env?.derived?.rain_state?.profile?.provisional ||
        a?.environment?.soil?.profile?.provisional ||
        a?.environment?.rain?.profile?.provisional) &&
        "Provisional calibration",
    ].filter(Boolean);
    const row = [esc(id) + "<small>" + esc(status.join(" · ")) + "</small>"];
    if (movement) {
      const f = stale
        ? undefined
        : v?.assessment?.nodes?.find((n) => n.node === id)?.features;
      const angle = m?.inclination_deg ?? (f?.T?.available ? f.T.value : null);
      const trend = f?.D?.available ? f.D.value : null;
      const detail = motion
        ? (motion.stale ? "Stale · " : "") + clock.stamp(motion.at)
        : "No motion reading";
      row.push(
        (angle == null
          ? !motion || motion.stale
            ? "—"
            : esc(explain(f?.T?.quality ?? m?.state))
          : fixed(angle) + "°") +
          (trend == null
            ? angle != null
              ? " · Trend unavailable"
              : ""
            : " · " + fixed(trend, 2, true) + "°/min") +
          "<small>" +
          esc(detail) +
          "</small>",
      );
    }
    if (environment) {
      const raw = (k: string) => env?.fields?.[k]?.value ?? env?.data[k] ?? "—";
      const soil = env?.derived?.soil_relative_percent?.value;
      const fresh = (k: string) =>
        env?.stale || env?.field_stale?.[k] ? " · Stale" : "";
      if (kind !== "EXP-05A")
        row.push(
          esc(raw("soil_raw")) +
            " / " +
            esc(env?.soil?.filtered ?? "—") +
            "<small>" +
            (typeof soil === "number"
              ? fixed(soil, 1) + "% relative"
              : "Relative level unavailable") +
            (env?.soil?.range?.clamped
              ? " · " + rangeLabel(env.soil.range.status)
              : "") +
            fresh("soil_raw") +
            "</small>",
        );
      if (kind !== "EXP-05B")
        row.push(
          esc(raw("rain_raw")) +
            " · " +
            esc(env?.derived?.rain_state?.value ?? "Unknown") +
            fresh("rain_raw"),
        );
    }
    return row;
  });
  const headings = [
    "Node",
    ...(movement ? ["Relative inclination · trend"] : []),
    ...(environment && kind !== "EXP-05A" ? ["Soil ADC · raw / filtered"] : []),
    ...(environment && kind !== "EXP-05B" ? ["Rain ADC · plate"] : []),
  ];
  paint(
    el("expLive"),
    `<h2>${r ? "Live measurements" : "Before recording"}</h2><p>${intro}</p>${offline ? "<p>Showing the last available measurements.</p>" : ""}${table(headings, rows, "Select at least one node.")}`,
  );
}

async function save(payload: Record<string, unknown>, clearNote = false) {
  if (busy || controls.disabled) return;
  const r = detail?.experiment;
  const url = path + (r ? "/" + r.id + "/events" : "");
  const key = Array.from(crypto.getRandomValues(new Uint8Array(16)), (n) =>
    n.toString(16).padStart(2, "0"),
  ).join("");
  const page = route;
  serial++;
  busy = true;
  lock();
  notice.textContent = "Saving…";
  const controller = new AbortController(),
    timeout = setTimeout(() => controller.abort(), 10000);
  try {
    const response = await fetch("/api/v1/" + url, {
      method: "POST",
      mode: "same-origin",
      redirect: "error",
      signal: controller.signal,
      headers: {
        "X-Slopewatch-Action": "experiment",
        "Content-Type": "application/json",
      },
      body: JSON.stringify({
        request_id: key,
        revision: r?.revision ?? 0,
        ...payload,
      }),
    });
    if (route !== page) return;
    if (response.status === 403) {
      notice.textContent = "Recording access denied.";
      return;
    }
    if (response.status === 409) {
      notice.textContent =
        "The run changed or this action is out of order. Review the timeline.";
      return;
    }
    if (response.status === 400) {
      notice.textContent =
        "Check the reference, unit and experiment settings. Nothing was recorded.";
      return;
    }
    if (!response.ok) throw Error();
    const result = await response.json();
    if (route !== page) return;
    if (!r) {
      location.hash = "experiments/" + result.id;
      return;
    }
    before = 0;
    if (r.ended_at) showResults();
    notice.textContent = `Recorded #${result.revision} · ${siteClock(r.context.timezone).time(result.at)}`;
    if (clearNote) {
      const text = controls.querySelector<HTMLTextAreaElement>("textarea");
      if (text) text.value = "";
    }
  } catch {
    if (route === page)
      notice.textContent =
        "Save unconfirmed. Check the timeline before repeating. Use a retrospective note for missed actions.";
  } finally {
    clearTimeout(timeout);
    busy = false;
    valid = false;
    lock();
    if (route) await refresh();
  }
}

controls.onchange = (e) => {
  const input = e.target as HTMLInputElement;
  if (input.name === "template" && catalog)
    configure(catalog.templates.find((p) => p.id === input.value)!);
  if (input.name === "type") {
    const note = input.value !== "marker";
    const group = el("expValue");
    group.hidden = note;
    group
      .querySelectorAll<HTMLInputElement | HTMLSelectElement>("input,select")
      .forEach((n) => (n.disabled = note));
    controls.querySelector("textarea")!.required = note;
  }
  if (detail) geometry(detail.experiment);
  live();
};
controls.oninput = () => {
  if (detail) geometry(detail.experiment);
};
controls.onsubmit = (e) => {
  e.preventDefault();
  const form = e.target as HTMLFormElement;
  const f = new FormData(form);
  const str = (name: string) => String(f.get(name) ?? "").trim();
  notice.textContent = "";
  if (form.id === "expClarify") {
    if (str("notes"))
      void save(
        { event: { type: "retrospective", notes: str("notes") } },
        true,
      );
    return;
  }
  const consistent = (value: string, source: string) => {
    if (
      !source ||
      Boolean(value) === ["estimated", "measured"].includes(source)
    )
      return true;
    notice.textContent = value
      ? "Clear the value for unknown or inapplicable measurements."
      : "A measured or estimated reference needs a value.";
    return false;
  };
  if (form.id === "expStart") {
    const nodes = f.getAll("nodes");
    if (!nodes.length) {
      notice.textContent = "Select at least one participating node.";
      return;
    }
    const parameters: Record<string, number | string> = {};
    for (const name of [
      "length_mm",
      "height_uncertainty_mm",
      "settle_s",
      "observe_s",
      "soil_mass_g",
      "depth_mm",
    ])
      if (str(name)) parameters[name] = Number(str(name));
    if (str("minutes")) parameters.observe_s = 60 * Number(str("minutes"));
    if (str("soil")) parameters.soil = str("soil");
    if (str("initial_moisture"))
      parameters.initial_moisture = str("initial_moisture");
    for (const [value, source] of [
      ["length_mm", "length_source"],
      ["soil_mass_g", "soil_mass_source"],
      ["depth_mm", "depth_source"],
    ]) {
      if (!f.has(source)) continue;
      if (!consistent(str(value), str(source))) return;
      if (str(source) || !str(value))
        parameters[source] = str(source) || "unknown";
    }
    if (str("height_uncertainty_mm") && !str("length_mm")) {
      notice.textContent = "Height uncertainty requires a pivot distance.";
      return;
    }
    void save({
      start: {
        name: str("name"),
        site: picker.value,
        nodes,
        template: str("template"),
        parameters,
        notes: str("notes"),
      },
    });
  } else if (detail) {
    const confirm = form.id === "expConfirm";
    const pressed = (e as SubmitEvent).submitter as HTMLButtonElement | null;
    const applied = confirm && pressed?.name === "applied";
    if (
      applied &&
      str("value") &&
      Number(str("value")) !== Number(pressed.value)
    ) {
      notice.textContent =
        "Use Confirm action to save the entered count, or clear it before applying the suggestion.";
      return;
    }
    const value = applied ? pressed.value : str("value");
    const provenance = applied
      ? ""
      : str("provenance") || (confirm && !value ? "unknown" : "");
    if (!consistent(value, provenance)) return;
    if (!confirm && Boolean(value) !== Boolean(str("unit"))) {
      notice.textContent = "Enter both a reference value and its unit.";
      return;
    }
    void save(
      {
        event: {
          type: confirm ? "confirm" : str("type"),
          step: detail.experiment.current,
          label: str("label"),
          node: str("node"),
          notes: str("notes"),
          ...(provenance ? { provenance } : {}),
          ...(applied ? { applied_target: true } : {}),
          ...(value ? { value: Number(value), unit: str("unit") } : {}),
        },
      },
      !confirm,
    );
  }
};
el("experiments").onclick = (e) => {
  const button = (e.target as Element).closest("button");
  if (!button || busy) return;
  const { before: cursor, mark, action } = button.dataset;
  if (cursor != null) {
    before = Number(cursor);
    void refresh();
    return;
  }
  if (!detail) return;
  if (mark != null)
    void save({
      event: {
        type: "marker",
        label: detail.experiment.plan.actions![Number(mark)],
      },
    });
  if (action) {
    const notes =
      action === "skip"
        ? controls.querySelector<HTMLInputElement>(
            "#expConfirm input[name=notes]",
          )?.value
        : undefined;
    void save({
      event: { type: action, step: detail.experiment.current, notes },
    });
  }
};
