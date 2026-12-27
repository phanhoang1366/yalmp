import { el } from "./ui";
import type { View } from "./decision";

const panel = el("resetWarning") as HTMLDetailsElement;
const form = panel.querySelector("form")!;
const submit = form.querySelector("button[type=submit]") as HTMLButtonElement;
const reason = el("resetReason") as HTMLInputElement;
const confirm = el("resetConfirm") as HTMLInputElement;
const cancel = el("resetCancel") as HTMLButtonElement;
const status = el("resetStatus");

// Keep the draft out of the one-second decision redraw. A change of site,
// warning or maintenance interval requires a new confirmation.
export class WarningReset {
  private site = "";
  private token = "";
  private setBusy(busy: boolean) {
    for (const control of [submit, cancel, reason, confirm])
      control.disabled = busy;
  }

  constructor(refresh: () => void) {
    cancel.onclick = () => {
      this.clear();
      panel.querySelector("summary")!.focus();
    };
    form.oninput = () => reason.setCustomValidity("");
    form.onsubmit = async (event) => {
      event.preventDefault();
      const { site, token } = this;
      if (
        submit.disabled ||
        !token ||
        !confirm.checked ||
        panel.hidden ||
        !panel.open
      )
        return;
      if (!reason.value.trim()) {
        reason.setCustomValidity("Enter a reason for the reset.");
        reason.reportValidity();
        return;
      }
      this.setBusy(true);
      status.textContent = "Saving reset…";
      try {
        const response = await fetch(
          "/api/v1/warnings/" + encodeURIComponent(site) + "/reset",
          {
            method: "POST",
            headers: {
              "Content-Type": "application/json",
              "X-Slopewatch-Action": "warning-reset",
            },
            body: JSON.stringify({
              token,
              confirm: true,
              reason: reason.value.trim(),
            }),
          },
        );
        if (this.token !== token) return;
        if (response.ok) {
          this.clear();
          panel.hidden = true;
          status.textContent =
            "Assessment reset. Waiting for the updated decision.";
        } else {
          confirm.checked = false;
          status.textContent =
            response.status === 409
              ? "Warning or maintenance changed. Review the latest site assessment."
              : response.status === 403
                ? "Administrator access required."
                : "Reset failed. Check warning history before trying again.";
        }
      } catch {
        if (this.token === token) {
          confirm.checked = false;
          status.textContent =
            "Reset unconfirmed. Check warning history before trying again.";
        }
      } finally {
        this.setBusy(false);
        refresh();
      }
    };
  }

  private clear() {
    form.reset();
    reason.setCustomValidity("");
    panel.open = false;
    status.textContent = "";
  }

  update(v?: View, tokens?: Record<string, string>) {
    const site = v?.site ?? "";
    const token =
      v?.quality === "paused" && typeof tokens?.[site] === "string"
        ? tokens[site]
        : "";
    if (token && site === this.site && token === this.token) return;
    this.clear();
    this.site = site;
    this.token = token;
    panel.hidden = !token;
    if (!v || !tokens) return;
    if (token) {
      el("resetEffect").textContent =
        `This changes ${v.name} from ${v.state} to UNASSESSED.`;
    } else if (
      v.recovery?.blockers.some(
        (b) =>
          b.code === "baseline_changed" || b.code === "calibration_changed",
      )
    ) {
      status.textContent =
        "An administrative reset requires all site nodes to be in maintenance.";
    }
  }
}
