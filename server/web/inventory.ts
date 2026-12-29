import { el, paint } from "./ui";
import { NodeFilters } from "./nodeFilters";
import type { Station } from "./main";
import type { Sites, Site } from "./assessment";

const savedGroups = "slopewatch.collapsedSites";
type Group = { id: string; name: string; site?: Site; members: Station[] };
const compare = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
function groupsFor(nodes: Station[], sites?: Site[]) {
  // Only the configured inventory assigns membership. The packet's site is optional context.
  const membership = new Map<string, Group>();
  const groups: Group[] = [];
  for (const site of sites ?? []) {
    const group: Group = { site, id: site.id, name: site.name, members: [] };
    groups.push(group);
    for (const n of site.nodes) membership.set(n.id, group);
  }
  groups.sort((a, b) => compare(a.name, b.name) || compare(a.id, b.id));
  const other: Group = {
    id: sites ? "" : "?",
    name: sites ? "Unassigned" : "Membership unavailable",
    members: [],
  };
  groups.push(other);
  for (const n of nodes) (membership.get(n.node) ?? other).members.push(n);
  for (const group of groups)
    group.members.sort((a, b) => compare(a.node, b.node));
  return groups.filter((g) => g.members.length);
}
export function displayName(n: Station) {
  const name = n.meta?.display_name ?? n.meta?.name;
  return typeof name === "string" && name !== n.node ? name.trim() : "";
}
export function connectivity(n: Station, offline: boolean) {
  return offline && n.state === "Reporting" ? "Unverified" : n.state;
}
function totals(g: Group, sites: Sites | undefined, offline: boolean) {
  const total = g.site?.nodes.length ?? g.members.length;
  const facts = [`${total} ${total === 1 ? "node" : "nodes"}`];
  if (g.site) {
    if (g.members.length !== total) facts.push(g.members.length + " listed");
    const s = sites?.summaries[g.id];
    if (s) {
      facts.push(
        s.eligible
          ? `${s.reporting} of ${s.eligible} eligible reporting`
          : "0 eligible",
      );
      if (s.maintenance) facts.push(s.maintenance + " in maintenance");
      if (offline) facts.push("Unverified");
    }
  } else {
    const maintained = g.members.filter((n) => n.maintenance).length;
    const reporting = g.members.filter(
      (n) => !n.maintenance && connectivity(n, offline) === "Reporting",
    ).length;
    facts.push(reporting + " reporting");
    if (maintained) facts.push(maintained + " in maintenance");
  }
  return facts.join(" · ");
}

export class NodeInventory {
  private table = el("nodes").querySelector("table")!;
  private groups: Group[] = [];
  private sites?: Site[];
  private offline = false;
  private filters = new NodeFilters(() => {
    this.temporary.clear();
    this.apply();
  });
  private collapsed = new Set<string>();
  private temporary = new Set<string>();
  private bodies = new Map<string, HTMLTableSectionElement>();
  private rows = new Map<string, HTMLTableRowElement>();
  constructor(
    private cells: (n: Station) => string[],
    private map: (matches: Station[], active: boolean) => void,
  ) {
    try {
      const saved = JSON.parse(localStorage.getItem(savedGroups) ?? "null");
      if (Array.isArray(saved))
        this.collapsed = new Set(saved.filter((id) => typeof id === "string"));
    } catch {
      /* Collapse remains available without storage. */
    }
  }
  leave() {
    this.filters.close(false);
  }
  private body(g: Group) {
    const body = this.table.createTBody();
    const head = body.insertRow();
    head.className = "siteGroup";
    head.innerHTML = `<th scope="rowgroup" colspan="5"><div>
      <button type="button" class="foldSite"><svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true"><path d="m6 3 6 6-6 6" fill="none" stroke="currentColor" stroke-width="2"/></svg></button>
      ${g.site ? `<a href="#site/${encodeURIComponent(g.id)}"></a>` : "<span></span>"}<small></small></div></th>`;
    head.querySelector("button")!.onclick = () => {
      const closed = this.closed;
      if (closed.has(g.id)) closed.delete(g.id);
      else closed.add(g.id);
      if (!this.filters.active && this.sites) {
        try {
          localStorage.setItem(savedGroups, JSON.stringify([...closed]));
        } catch {
          /* In memory only. */
        }
      }
      this.apply(false);
    };
    this.bodies.set(g.id, body);
    return body;
  }
  private get closed() {
    return this.filters.active ? this.temporary : this.collapsed;
  }
  update(nodes: Station[], sites: Sites | undefined, offline: boolean) {
    this.offline = offline;
    if (sites) this.sites = sites.sites;
    const notice = el("inventoryNotice");
    notice.hidden = !!sites;
    if (!sites)
      notice.textContent = this.sites
        ? "Site data unavailable. Showing last known membership."
        : "Site membership unavailable.";
    this.groups = groupsFor(nodes, this.sites);
    this.filters.update(
      this.groups.map((g) => ({
        id: g.id,
        name: g.name,
        count: g.members.length,
      })),
      !!this.sites,
    );

    // Keep links and disclosure buttons mounted while readings refresh.
    const ids = new Set(nodes.map((n) => n.node));
    for (const [id, row] of this.rows)
      if (!ids.has(id)) {
        row.remove();
        this.rows.delete(id);
      }
    const groups = new Set(this.groups.map((g) => g.id));
    for (const [id, body] of this.bodies)
      if (!groups.has(id)) {
        body.remove();
        this.bodies.delete(id);
      }
    let previous: Element = this.table.tHead!;
    for (const g of this.groups) {
      const body = this.bodies.get(g.id) ?? this.body(g);
      if (previous.nextElementSibling !== body) previous.after(body);
      previous = body;
      const head = body.rows[0];
      const button = head.querySelector("button")!;
      const name = button.nextElementSibling!;
      if (name.textContent !== g.name) name.textContent = g.name;
      button.setAttribute("aria-label", "Toggle " + g.name);
      const counts = totals(g, sites, offline);
      if (name.nextElementSibling!.textContent !== counts)
        name.nextElementSibling!.textContent = counts;
      let prev = head;
      for (const n of g.members) {
        let row = this.rows.get(n.node);
        if (!row) {
          row = document.createElement("tr");
          row.className = "nodeRow";
          for (let i = 0; i < 5; i++) row.insertCell();
          this.rows.set(n.node, row);
        }
        if (prev.nextElementSibling !== row) prev.after(row);
        prev = row;
        this.cells(n).forEach((html, i) => {
          const cell = row.cells[i];
          const focused = Array.from(cell.querySelectorAll("button")).indexOf(
            document.activeElement as HTMLButtonElement,
          );
          paint(cell, html);
          if (focused >= 0)
            cell
              .querySelectorAll("button")
              [focused]?.focus({ preventScroll: true });
        });
      }
    }
    this.apply();
  }
  private apply(updateMap = true) {
    const matches: Station[] = [];
    for (const g of this.groups) {
      const body = this.bodies.get(g.id)!;
      const closed = this.closed.has(g.id);
      body
        .querySelector("button")!
        .setAttribute("aria-expanded", String(!closed));
      const before = matches.length;
      for (const n of g.members) {
        const state = n.maintenance
          ? "Maintenance"
          : connectivity(n, this.offline);
        const match = this.filters.matches(
          g.id,
          g.name,
          n.node,
          displayName(n),
          state,
        );
        this.rows.get(n.node)!.hidden = !match || closed;
        if (match) matches.push(n);
      }
      body.hidden = matches.length === before;
    }
    this.filters.result(matches.length, this.rows.size);
    const empty = el("nodeEmpty");
    empty.hidden = !!this.rows.size;
    if (!empty.hidden) empty.textContent = "No nodes have reported.";
    this.table.hidden = !matches.length;
    if (updateMap) this.map(matches, this.filters.active);
  }
}
