import { el, escapeText as esc, get, paint, table } from "./ui";
import { local } from "./time";

export type Receipt = {
  id: number;
  status: string;
  attempts: number;
  error: string | null;
  delivered: number | null;
};
type Entry = Receipt & {
  site: string;
  title: string;
  preview: string;
  created: number;
  next_attempt: number | null;
  transition_id: number | null;
  message_id: string | null;
};
type Report = {
  mode: string;
  configured: boolean;
  external: boolean;
  can_test: boolean;
  test_wait_ms: number;
  days: number;
  recent: Entry[];
  last_accepted: number;
  last_failed: number;
  last_error: string;
  counts: Record<string, number>;
};

export function notice(mode?: string) {
  switch (mode) {
    case "enabled":
      return "Experimental monitoring. Discord notifications are enabled.";
    case "dry-run":
      return "Experimental monitoring. Notification previews are recorded locally.";
    case "disabled":
      return "Experimental monitoring. External notifications are disabled.";
    default:
      return "Experimental monitoring. Notification status unavailable.";
  }
}
export function deliveryStatus(status: string) {
  const names: Record<string, string> = {
    pending: "Pending",
    sending: "Sending",
    delivered: "Accepted by Discord",
    retrying: "Retry pending",
    failed: "Failed",
    suppressed: "Suppressed",
    expired: "Expired",
    "dry-run": "Local preview",
  };
  return names[status] ?? "Unknown";
}
const output = el("notificationResult");
const test = el("testNotification") as HTMLButtonElement;
let loading = false,
  sending = false,
  lastTest = 0;
const stamp = (t: number) => (t ? esc(local(t)) : "None recorded");
function render(r: Report) {
  const c = r.counts;
  const rows = r.recent.map((x) => [
    stamp(x.created),
    esc(x.site || "System"),
    `<details data-key="delivery-${x.id}"><summary>${esc(x.title)}</summary><small>N${x.id}${x.transition_id ? " · Decision #" + x.transition_id : ""}</small>${esc(x.preview).replaceAll("\n", "<br>")}${x.message_id ? "<small>Discord message " + esc(x.message_id) + "</small>" : ""}</details>`,
    esc(deliveryStatus(x.status)) +
      (x.error ? "<small>" + esc(x.error) + "</small>" : "") +
      (x.delivered
        ? "<small>" + stamp(x.delivered) + "</small>"
        : x.next_attempt
          ? "<small>Retry after " + stamp(x.next_attempt) + "</small>"
          : ""),
    String(x.attempts),
  ]);
  const facts = [
    ["Discord destination", r.configured ? "Configured" : "Unconfigured"],
    [
      "Pending · retrying",
      (c.pending ?? 0) + (c.sending ?? 0) + " · " + (c.retrying ?? 0),
    ],
    ["Accepted · failed", (c.delivered ?? 0) + " · " + (c.failed ?? 0)],
    ["Expired · suppressed", (c.expired ?? 0) + " · " + (c.suppressed ?? 0)],
    ["Last acceptance", stamp(r.last_accepted)],
    [
      "Last failed attempt",
      stamp(r.last_failed) +
        (r.last_error ? "<small>" + esc(r.last_error) + "</small>" : ""),
    ],
  ];
  paint(
    el("notifications"),
    `<p>${notice(r.mode)}</p><dl>${facts.map(([k, v]) => "<dt>" + k + "</dt><dd>" + v + "</dd>").join("")}</dl>
 <small>Last ${r.days} days. Discord acceptance does not confirm receipt by a person.</small>
 <details data-key="recent"><summary>Recent notifications (${rows.length})</summary>${table(["Time", "Site", "Event", "Delivery", "Attempts"], rows, "No notifications recorded.")}</details>`,
  );
  test.hidden = !r.can_test || r.mode === "disabled";
  test.dataset.mode = r.mode;
  test.textContent = r.external
    ? "Send test notification"
    : "Record test preview";
  test.disabled = sending || r.test_wait_ms > 0;
  if (lastTest) {
    const entry = r.recent.find((e) => e.id === lastTest);
    if (entry)
      output.textContent =
        "Test N" +
        entry.id +
        " · " +
        deliveryStatus(entry.status) +
        (entry.error ? " · " + entry.error : "");
  }
}
export async function updateNotifications() {
  if (loading || sending || document.hidden) return;
  loading = true;
  try {
    render(await get<Report>("notifications"));
  } catch {
    paint(
      el("notifications"),
      "<p class='warn'>Notification status unavailable.</p>",
    );
    test.hidden = true;
  } finally {
    loading = false;
  }
}
test.onclick = async () => {
  if (test.disabled || sending) return;
  sending = test.disabled = true;
  lastTest = 0;
  output.textContent = "Recording test…";
  try {
    const response = await fetch("/api/v1/notifications/test", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Slopewatch-Action": "notification-test",
      },
      body: JSON.stringify({
        request_id: crypto.randomUUID(),
        mode: test.dataset.mode,
      }),
    });
    if (!response.ok) {
      output.textContent =
        response.status === 429
          ? "Wait 30 seconds between tests."
          : response.status === 403
            ? "Administrator access required."
            : response.status === 409
              ? "Notifications are disabled or the mode changed. Refresh before testing."
              : "Check recent notifications before trying again.";
      return;
    }
    const record = await response.json();
    lastTest = record.id;
    output.textContent =
      "Test N" + lastTest + " · " + deliveryStatus(record.status);
  } catch {
    output.textContent =
      "Test unconfirmed. Check recent notifications before trying again.";
  } finally {
    sending = false;
    void updateNotifications();
  }
};
