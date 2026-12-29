import type { Station } from "./main";
import type { StationMap } from "./stationMap";
import { local } from "./time";
import { duration } from "./diagnostics";
export type Provider = { tiles: string; credit: string };
export type Place = {
  id: string;
  point: [number, number];
  mode: string;
  radius?: number;
  altitude?: number;
  at?: number;
  ttl: number;
  state: string;
  stale: boolean;
};
function locate(n: Station, offline: boolean): Place | undefined {
  const pos = n.latest.POS;
  const state = offline && n.state === "Reporting" ? "Unverified" : n.state;
  if (pos) {
    const d = pos.data;
    if (
      typeof d.latitude_deg === "number" &&
      typeof d.longitude_deg === "number" &&
      d.valid === true
    )
      return {
        id: n.node,
        point: [d.latitude_deg, d.longitude_deg],
        at: pos.at,
        ttl: pos.ttl_ms,
        mode: pos.mode || "unspecified",
        state,
        stale: pos.stale || offline || n.state !== "Reporting",
        radius:
          typeof d.horizontal_accuracy_m === "number"
            ? d.horizontal_accuracy_m
            : undefined,
        altitude: typeof d.altitude_m === "number" ? d.altitude_m : undefined,
      };
  }
  if (n.installation)
    return {
      id: n.node,
      point: n.installation,
      ttl: 0,
      state,
      mode: "configured",
      stale: offline || state !== "Reporting",
    };
}
const el = (s: string) => document.getElementById(s)!;
const coords = (p: Place) => p.point.map((v) => v.toFixed(5) + "°").join(", ");
const privacy = "Opening a map shares the viewed area with the tile provider.";
export class Geography {
  private view = "";
  private inventory = false;
  private open = false;
  private id = "";
  private now = 0;
  private seconds = 900;
  private provider?: Provider;
  private offline = false;
  private places: Place[] = [];
  private restricted = false;
  private hasNodes = false;
  private empty = document.createElement("p");
  private map?: StationMap;
  private pending = false;
  private host = document.createElement("div");
  private button = el("inventorySwitch") as HTMLButtonElement;
  private location = el("location");
  constructor() {
    this.location.innerHTML =
      '<h2>Location</h2><p></p><div class="line"><button type="button">Show map</button><small></small></div>';
    this.location.querySelector("button")!.onclick = () => {
      this.open = !this.open;
      this.show();
    };
    this.button.onclick = () => {
      this.inventory = !this.inventory;
      this.show();
    };
    this.button.title = privacy;
    this.empty.setAttribute("role", "status");
    el("mapInventory").append(this.empty);
  }
  range(seconds: number) {
    this.seconds = seconds;
    this.show();
  }
  update(
    view: string,
    nodes: Station[],
    provider: Provider,
    now: number,
    offline: boolean,
    restricted = false,
  ) {
    if (this.view !== view) {
      this.dispose();
      this.view = view;
      this.open = false;
    }
    this.now = now;
    this.provider = provider;
    this.offline = offline;
    if (view !== "overview") return;
    this.restricted = restricted;
    this.hasNodes = nodes.length > 0;
    this.places = nodes.flatMap((n) => locate(n, offline) ?? []);
    this.button.hidden = !provider?.tiles || (!this.hasNodes && !restricted);
    if (this.button.hidden) this.inventory = false;
    this.show();
  }
  details(n?: Station) {
    const p = n && locate(n, this.offline);
    if (n?.node !== this.id) {
      this.dispose();
      this.open = false;
      this.id = n?.node ?? "";
    }
    this.location.hidden = !p;
    if (!p) {
      this.dispose();
      return;
    }
    this.places = [p];
    this.location.querySelector("p")!.textContent = [
      coords(p),
      p.mode === "configured"
        ? "Configured installation"
        : p.mode + " · measured",
      p.altitude != null ? "Altitude " + p.altitude.toFixed(1) + " m" : "",
      p.radius != null ? "Accuracy " + p.radius.toFixed(1) + " m" : "",
      n?.latest.POS?.data.fix_time_source === "estimated"
        ? "Estimated fix time"
        : "",
      p.at != null
        ? "Fix " +
          duration(Math.max(0, this.now - p.at) / 1000) +
          " ago · " +
          local(p.at) +
          (p.stale ? " · Stale or unverified" : "")
        : "",
    ]
      .filter(Boolean)
      .join(" · ");
    this.location.querySelector("small")!.textContent = this.provider?.tiles
      ? privacy
      : "External maps disabled";
    this.show();
  }
  private dispose() {
    this.map?.remove();
    this.map = undefined;
    this.host.remove();
    this.host.replaceChildren();
  }
  private async show() {
    const single = this.view === "node";
    const enabled =
      !!this.provider?.tiles && (!single || this.places.length > 0);
    const visible =
      enabled &&
      (single ? this.open : this.view === "overview" && this.inventory);
    if (single) {
      const button = this.location.querySelector("button")!;
      button.hidden = !enabled;
      button.textContent = visible ? "Hide map" : "Show map";
    } else {
      el("nodes").hidden = visible;
      el("mapInventory").hidden = !visible;
      this.button.textContent = visible ? "Table" : "Map";
      this.empty.hidden = !!this.places.length || !this.hasNodes;
      this.empty.textContent = this.restricted
        ? "No matching nodes have usable positions."
        : "No nodes have usable positions.";
    }
    if (!visible) {
      this.dispose();
      return;
    }
    // Keep the operator's zoom and center through a temporarily empty filter.
    this.host.hidden = !this.places.length;
    if (this.host.hidden && !this.map) return;
    if (!this.map) {
      if (this.pending) return;
      this.pending = true;
      const parent = single ? this.location : el("mapInventory");
      parent.append(this.host);
      this.host.textContent = "Loading map…";
      try {
        const { StationMap } = await import("./stationMap");
        if (this.host.parentElement !== parent || !this.places.length) {
          this.pending = false;
          void this.show();
          return;
        }
        this.map = new StationMap(this.host, this.provider!, single);
      } catch {
        this.host.textContent =
          "Map unavailable. Coordinates remain available in node details.";
        return;
      } finally {
        this.pending = false;
      }
    }
    this.map.update(this.places, this.now, this.seconds);
  }
}
