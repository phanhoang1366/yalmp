import type { Station } from "./main";
import { local } from "./time";
export type Maintenance = {
  id: number;
  started_at: number;
  expires_at: number | null;
  reason: string;
};
const until = new Intl.DateTimeFormat(undefined, {
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  timeZoneName: "short",
});
export const maintenanceLabel = (m: Maintenance) =>
  m.expires_at
    ? "Maintenance until " + until.format(m.expires_at)
    : "Maintenance until manually disabled";

const root = document.getElementById("management")!;
const form = root.querySelector("form")!;
const submit = form.querySelector("button")!;
const notice = document.getElementById("maintenanceNotice")!;
let selected = "",
  busy = false;

export function management(
  n: Station | undefined,
  canEdit: boolean,
  failed: boolean,
  refresh: () => void,
) {
  const m = n?.maintenance;
  root.hidden = !n || (!canEdit && !m);
  if (!n) return;
  const node = n.node;
  if (selected !== node) {
    selected = node;
    form.reset();
    notice.textContent = "";
  }
  const state = document.getElementById("maintenanceState")!;
  state.textContent = m
    ? m.expires_at
      ? "On until " + until.format(m.expires_at)
      : "On until manually disabled"
    : "Off";
  state.title = m?.expires_at ? local(m.expires_at) : "";
  document.getElementById("maintenanceReason")!.textContent = m?.reason
    ? "Reason — " + m.reason
    : "";
  for (const label of form.querySelectorAll("label"))
    label.hidden = !!m || !canEdit;
  submit.hidden = !canEdit;
  submit.disabled = busy || failed;
  submit.textContent = m ? "End maintenance" : "Start maintenance";
  submit.setAttribute("aria-describedby", "maintenanceHelp");
  form.onsubmit = async (event) => {
    event.preventDefault();
    if (!canEdit || busy || failed) return;
    busy = true;
    submit.disabled = true;
    notice.textContent = "Saving…";
    const controller = new AbortController(),
      timeout = setTimeout(() => controller.abort(), 10000);
    try {
      const headers = new Headers({ "X-Slopewatch-Action": "maintenance" });
      if (m) headers.set("If-Match", '"' + m.id + '"');
      else headers.set("Content-Type", "application/json");
      const response = await fetch(
        "/api/v1/nodes/" + encodeURIComponent(node) + "/maintenance",
        {
          method: m ? "DELETE" : "PUT",
          headers,
          mode: "same-origin",
          redirect: "error",
          body: m
            ? undefined
            : JSON.stringify(Object.fromEntries(new FormData(form))),
          signal: controller.signal,
        },
      );
      if (selected === node) {
        notice.textContent = response.ok
          ? "Maintenance updated."
          : response.status === 403
            ? "Maintenance access denied."
            : response.status === 412
              ? "Maintenance changed. Check the current interval."
              : "Could not update maintenance.";
        if (response.ok) form.reset();
      }
    } catch {
      if (selected === node)
        notice.textContent =
          "Could not confirm the update. Check the current interval.";
    } finally {
      clearTimeout(timeout);
      busy = false;
      refresh();
    }
  };
}
