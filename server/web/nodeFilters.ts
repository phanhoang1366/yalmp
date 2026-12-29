import { el } from "./ui";

const toggle = el("filterToggle");
const panel = el("nodeFilters") as HTMLDialogElement;
const search = el("nodeSearch") as HTMLInputElement;
const mobile = matchMedia("(max-width: 760px)");
const storageKey = "slopewatch.nodeFilters";
const statuses = [
  "Reporting",
  "Disconnected",
  "Maintenance",
  "Stale",
  "Unverified",
  "Unknown",
];

type Option = { id: string; name: string; count?: number };
type Selection = string[] | null;

// null follows the complete inventory, including future additions. [] is
// intentional and must survive an empty result and a reload.
function selection(value: unknown): Selection {
  return Array.isArray(value) && value.every((x) => typeof x === "string")
    ? value
    : null;
}
function reconcile(saved: Selection, options: Option[]): Selection {
  if (!saved || !options.length || !saved.length) return saved;
  const ids = options.filter((o) => saved.includes(o.id)).map((o) => o.id);
  return !ids.length || ids.length === options.length ? null : ids;
}

class Choices {
  private options: Option[] = [];
  private boxes = new Map<string, HTMLInputElement>();
  private all: HTMLInputElement;
  selected: Selection = null;
  constructor(
    private root: HTMLElement,
    private changed: () => void,
  ) {
    this.all = this.add(
      root.id === "filterSites" ? "All sites" : "All statuses",
    );
    this.all.onchange = () => {
      this.selected = this.all.checked ? null : [];
      this.sync();
      this.changed();
    };
  }
  private add(label: string) {
    const row = document.createElement("label"),
      box = document.createElement("input");
    box.type = "checkbox";
    row.append(box, document.createTextNode(label));
    this.root.append(row);
    return box;
  }
  set(options: Option[], saved = this.selected) {
    this.options = options;
    this.selected = reconcile(saved, options);
    const seen = new Set(options.map((o) => o.id));
    for (const [id, box] of this.boxes)
      if (!seen.has(id)) {
        box.parentElement!.remove();
        this.boxes.delete(id);
      }
    this.all.parentElement!.hidden = options.length < 2;
    let prev = this.all.parentElement!;
    for (const o of options) {
      let box = this.boxes.get(o.id);
      if (!box) {
        box = this.add("");
        box.value = o.id;
        this.boxes.set(o.id, box);
        box.onchange = () => {
          const ids = this.options
            .filter((o) => this.boxes.get(o.id)!.checked)
            .map((o) => o.id);
          this.selected = ids.length === this.options.length ? null : ids;
          this.sync();
          this.changed();
        };
      }
      const row = box.parentElement!;
      const text = o.name + (o.count == null ? "" : ` (${o.count})`);
      if (row.lastChild!.textContent !== text)
        row.lastChild!.textContent = text;
      if (prev.nextElementSibling !== row) prev.after(row);
      prev = row;
    }
    this.sync();
  }
  private sync() {
    this.all.checked = this.selected === null;
    this.all.indeterminate = !!this.selected?.length;
    for (const [id, box] of this.boxes) box.checked = this.includes(id);
  }
  includes(id: string) {
    return this.selected === null || this.selected.includes(id);
  }
  reset() {
    this.selected = null;
    this.sync();
  }
}

export class NodeFilters {
  private sites: Choices;
  private status: Choices;
  private query = "";
  private sheet = false;
  private heading = panel.querySelector("h2")!;
  private count = 0;
  private saved = "";
  constructor(private changed: () => void) {
    const apply = () => this.apply();
    this.sites = new Choices(el("filterSites"), apply);
    this.status = new Choices(el("filterStatus"), apply);
    try {
      this.saved = sessionStorage.getItem(storageKey) ?? "null";
      const saved = JSON.parse(this.saved);
      if (typeof saved?.query === "string") search.value = saved.query;
      this.sites.selected = selection(saved?.sites);
      this.status.selected = selection(saved?.status);
    } catch {
      /* Storage may be disabled. */
    }
    this.status.set(
      statuses.map((id) => ({
        id,
        name: id === "Stale" ? "Stale connection" : id,
      })),
    );
    search.oninput = apply;
    for (const button of document.querySelectorAll<HTMLButtonElement>(
      "#overview [data-reset]",
    ))
      button.onclick = () => {
        search.value = "";
        this.sites.reset();
        this.status.reset();
        this.apply();
        if (!panel.open) toggle.focus({ preventScroll: true });
      };
    toggle.onclick = () => (panel.open ? this.close() : this.open());
    el("filterDone").onclick = () => this.close();
    document.addEventListener("keydown", (e) => {
      if (panel.open && e.key === "Escape") {
        e.preventDefault();
        this.close();
      }
    });
    const outside = (e: Event) => {
      if (
        !panel.open ||
        this.sheet ||
        panel.contains(e.target as Node) ||
        toggle.contains(e.target as Node)
      )
        return;
      this.close(false);
    };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("focusin", outside);
    panel.addEventListener("cancel", (e) => {
      e.preventDefault();
      this.close();
    });
    panel.onclick = (e) => {
      if (e.target === panel && e.clientY < panel.getBoundingClientRect().top)
        this.close();
    };
    const place = () => {
      if (panel.open) this.place();
    };
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, { passive: true });
    window.visualViewport?.addEventListener("resize", place);
    window.visualViewport?.addEventListener("scroll", place);
    mobile.addEventListener("change", () => {
      if (panel.open) {
        this.close(false);
        this.open();
      }
    });
  }
  private place() {
    const vp = window.visualViewport;
    const top = vp?.offsetTop ?? 0,
      height = vp?.height ?? innerHeight;
    const anchor = toggle.getBoundingClientRect();
    const below = top + height - anchor.bottom - 14;
    const above = anchor.top - top - 14;
    const flip = !this.sheet && below < 300 && above > below;
    const space = this.sheet
      ? height - 32
      : Math.min(height - 16, flip ? above : below);
    panel.style.maxHeight = Math.max(0, space) + "px";
    const box = panel.getBoundingClientRect();
    const y = this.sheet
      ? top + height - box.height
      : Math.max(
          top + 8,
          Math.min(
            flip ? anchor.top - box.height - 6 : anchor.bottom + 6,
            top + height - box.height - 8,
          ),
        );
    panel.style.top = y + "px";
    panel.style.left = this.sheet
      ? "0"
      : Math.max(
          8,
          Math.min(innerWidth - box.width - 8, anchor.right - box.width),
        ) + "px";
  }
  private open() {
    this.sheet = mobile.matches;
    // Only the desktop popover should focus a text input on opening.
    this.heading.autofocus = this.sheet;
    search.autofocus = !this.sheet;
    if (this.sheet) {
      document.documentElement.classList.add("filterModal");
      panel.showModal();
    } else panel.show();
    toggle.setAttribute("aria-expanded", "true");
    this.place();
    (this.sheet ? this.heading : search).focus({ preventScroll: true });
  }
  close(restore = true) {
    if (!panel.open) return;
    panel.close();
    document.documentElement.classList.remove("filterModal");
    toggle.setAttribute("aria-expanded", "false");
    if (restore) toggle.focus({ preventScroll: true });
  }
  update(options: Option[], available: boolean) {
    toggle.hidden = !options.length && !panel.open && !this.active;
    el("filterSites").hidden = !available || !options.length;
    if (available) this.sites.set(options);
    this.apply(false);
    if (panel.open) this.place();
  }
  private apply(notify = true) {
    this.query = search.value.trim().toLowerCase();
    this.count =
      Number(!!this.query) +
      Number(!!this.sites.selected) +
      Number(!!this.status.selected);
    toggle.classList.toggle("restricted", this.active);
    const label = toggle.querySelector("span")!;
    const text = this.active ? `Filter (${this.count})` : "Filter";
    if (label.textContent !== text) label.textContent = text;
    const saved = JSON.stringify({
      query: search.value.trim(),
      sites: this.sites.selected,
      status: this.status.selected,
    });
    if (saved !== this.saved)
      try {
        this.saved = saved;
        sessionStorage.setItem(storageKey, saved);
      } catch {
        /* In-memory filtering still works. */
      }
    if (notify) {
      this.changed();
      if (panel.open) this.place();
    }
  }
  get active() {
    return this.count > 0;
  }
  matches(
    site: string,
    title: string,
    id: string,
    name: string,
    status: string,
  ) {
    return (
      (el("filterSites").hidden || this.sites.includes(site)) &&
      this.status.includes(status) &&
      [site, title, id, name].some((s) => s.toLowerCase().includes(this.query))
    );
  }
  result(matches: number, total: number) {
    const root = el("filterSummary");
    root.hidden = !this.active || !total;
    const text = matches
      ? `Showing ${matches} of ${total} nodes`
      : "No nodes match the current filters.";
    const summary = root.querySelector("span")!;
    if (summary.textContent !== text) summary.textContent = text;
    root.querySelector("button")!.hidden = !!matches;
    const title =
      this.active && total
        ? `Filter nodes (${matches} of ${total})`
        : "Filter nodes";
    if (this.heading.textContent !== title) this.heading.textContent = title;
  }
}
