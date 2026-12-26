// Round before adding a sign so a tiny trend never reads as ±0.00.
export function fixed(n: number, digits = 2, signed = false) {
  const value = n.toFixed(digits);
  if (Number(value) === 0) return (0).toFixed(digits);
  return (signed && n > 0 ? "+" : "") + value;
}

export const escapeText = (s: unknown) =>
  String(s)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");

export const el = (id: string) => document.getElementById(id)!;
// Keep disclosure and keyboard state across snapshot refreshes.
const previous = new WeakMap<HTMLElement, string>();
export function paint(root: HTMLElement, html: string) {
  if (previous.get(root) === html) return;
  previous.set(root, html);
  const open = new Set(
    Array.from(
      root.querySelectorAll<HTMLDetailsElement>("details[open]"),
      (d) => d.dataset.key,
    ),
  );
  const active = root.contains(document.activeElement)
    ? (document.activeElement as HTMLElement)?.closest("details")?.dataset.key
    : undefined;
  const entry =
    root.contains(document.activeElement) &&
    document.activeElement?.classList.contains("entry");
  root.innerHTML = html;
  if (entry)
    root
      .querySelector<HTMLButtonElement>(".entry")
      ?.focus({ preventScroll: true });
  for (const d of root.querySelectorAll<HTMLDetailsElement>(
    "details[data-key]",
  )) {
    if (open.has(d.dataset.key)) d.open = true;
    if (active && active === d.dataset.key)
      d.querySelector("summary")?.focus({ preventScroll: true });
  }
}

export const table = (headers: string[], rows: string[][], empty: string) =>
  rows.length
    ? "<table><thead><tr>" +
      headers.map((h) => '<th scope="col">' + h + "</th>").join("") +
      "</tr></thead><tbody>" +
      rows
        .map(
          (row) =>
            "<tr>" +
            row
              .map(
                (v, i) =>
                  '<td data-label="' +
                  headers[i] +
                  '"><div>' +
                  v +
                  "</div></td>",
              )
              .join("") +
            "</tr>",
        )
        .join("") +
      "</tbody></table>"
    : empty;

export async function get<T>(
  path: string,
  timeout = 8000,
  cancel?: AbortSignal,
): Promise<T> {
  const controller = new AbortController(),
    timer = setTimeout(() => controller.abort(), timeout);
  const abort = () => controller.abort();
  cancel?.addEventListener("abort", abort);
  try {
    const r = await fetch("/api/v1/" + path, { signal: controller.signal });
    if (!r.ok) throw Error();
    return await r.json();
  } finally {
    clearTimeout(timer);
    cancel?.removeEventListener("abort", abort);
  }
}
