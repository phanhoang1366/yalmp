import * as L from "leaflet";
import "leaflet/dist/leaflet.css";
import type { Place, Provider } from "./geography";
type Fix = {
  at: number;
  lat: number;
  lon: number;
  session: string;
  break: boolean;
};
type Marker = {
  dot: L.CircleMarker;
  circle?: L.Circle;
  link: HTMLAnchorElement;
  popup: HTMLElement;
  entry: HTMLAnchorElement;
};
export class StationMap {
  private map: L.Map;
  private markers = new Map<string, Marker>();
  private initialized = false;
  private points: Place[] = [];
  private now = 0;
  private seconds = 0;
  private follow: HTMLInputElement;
  private track: HTMLInputElement;
  private route = L.polyline([], {
    color: "#1065b2",
    weight: 3,
    interactive: false,
  });
  private fixes: Fix[] = [];
  private key = "";
  private through = 0;
  private lastFix = 0;
  private full = 0;
  private controller?: AbortController;
  private message: HTMLElement;
  private entries: HTMLElement;
  private resize: ResizeObserver;
  constructor(
    root: HTMLElement,
    provider: Provider,
    private single: boolean,
  ) {
    root.innerHTML = `<div class="line"><button type="button">${single ? "Center on node" : "Fit nodes"}</button><label><input type="checkbox"> Follow</label><label><input type="checkbox"> Show path</label><small></small></div><div class="map" aria-label="Node locations"></div><small class="tileError" role="status"></small>`;
    const canvas = root.querySelector<HTMLElement>(".map")!;
    this.entries = document.createElement("div");
    this.entries.className = "mapLinks";
    root.append(this.entries);
    this.map = L.map(canvas, {
      zoomAnimation: false,
      fadeAnimation: false,
      markerZoomAnimation: false,
      inertia: false,
      scrollWheelZoom: false,
    });
    this.map.attributionControl.setPrefix(false);
    const credit = document.createElement("span");
    credit.textContent = provider.credit;
    const tiles = L.tileLayer(provider.tiles, {
      maxZoom: 19,
      updateWhenIdle: true,
      keepBuffer: 1,
      attribution:
        '© <a href="https://www.openstreetmap.org/copyright">OpenStreetMap contributors</a>' +
        (credit.textContent ? " · " + credit.innerHTML : ""),
    });
    tiles.on("tileerror", () => {
      root.querySelector(".tileError")!.textContent =
        "Map tiles unavailable. Node markers and readings are still available.";
    });
    tiles.addTo(this.map);
    this.resize = new ResizeObserver(() =>
      this.map.invalidateSize({ animate: false, pan: false }),
    );
    this.resize.observe(canvas);
    this.route.addTo(this.map);
    this.message = root.querySelector("small")!;
    [this.follow, this.track] = root.querySelectorAll("input");
    this.track.onchange = () => this.path();
    this.follow.onchange = () => {
      if (this.follow.checked) this.center();
    };
    root.querySelector("button")!.onclick = () => this.center();
  }
  private center() {
    const bounds = L.latLngBounds(this.points.map((p) => p.point));
    for (const p of this.points)
      if (p.radius) bounds.extend(L.latLng(p.point).toBounds(p.radius * 2));
    this.map.fitBounds(bounds, {
      padding: [32, 32],
      maxZoom: 16,
      animate: false,
    });
  }
  update(points: Place[], now: number, seconds: number) {
    const changed = this.points[0]?.at !== points[0]?.at;
    this.points = points;
    this.now = now;
    this.seconds = seconds;
    const ids = new Set(points.map((p) => p.id));
    for (const [id, m] of this.markers)
      if (!ids.has(id)) {
        m.dot.remove();
        m.circle?.remove();
        m.entry.remove();
        this.markers.delete(id);
      }
    for (const p of points) {
      let m = this.markers.get(p.id);
      if (!m) {
        const dot = L.circleMarker(p.point, {
          radius: 7,
          weight: 2,
          color: "white",
          fillOpacity: 1,
        }).addTo(this.map);
        const link = document.createElement("a");
        link.href = "#node/" + p.id;
        link.textContent = p.id;
        const popup = document.createElement("div");
        dot.bindTooltip(link, {
          permanent: true,
          direction:
            !this.single && this.markers.size % 2 === 1 ? "bottom" : "top",
          interactive: true,
          offset: [0, !this.single && this.markers.size % 2 === 1 ? 8 : -8],
        });
        dot.bindPopup(popup, { autoPan: false });
        const entry = link.cloneNode(true) as HTMLAnchorElement;
        if (!this.single) this.entries.append(entry);
        m = { dot, link, popup, entry };
        this.markers.set(p.id, m);
      }
      const color = p.stale ? "#a23c09" : "#006557";
      m.dot.setLatLng(p.point).setStyle({ fillColor: color });
      const status =
        p.state + (p.stale && p.at ? " · Fix unverified or stale" : "");
      const title = p.id + " · " + status;
      const summary =
        title + (p.mode === "configured" ? " · Configured" : " · Measured");
      if (m.entry.textContent !== summary) m.entry.textContent = summary;
      m.link.title = summary;
      m.popup.textContent =
        title +
        " · " +
        p.mode +
        " · " +
        p.point.map((v) => v.toFixed(5) + "°").join(", ") +
        (p.radius == null ? "" : " · ±" + p.radius.toFixed(1) + " m");
      if (p.radius != null) {
        if (!m.circle)
          m.circle = L.circle(p.point, {
            radius: p.radius,
            interactive: false,
            weight: 1,
            fillOpacity: 0.1,
          }).addTo(this.map);
        m.circle.setLatLng(p.point).setRadius(p.radius).setStyle({ color });
      } else {
        m.circle?.remove();
        m.circle = undefined;
      }
    }
    if (!points.length) return;
    const portable = this.single && points[0].mode === "portable";
    this.follow.parentElement!.hidden = this.track.parentElement!.hidden =
      !portable;
    if (!portable) this.track.checked = this.follow.checked = false;
    if (!this.initialized) {
      this.center();
      this.initialized = true;
    } else if (this.follow.checked && changed)
      this.map.panTo(points[0].point, { animate: false });
    void this.path();
  }
  private async path() {
    const p = this.points[0],
      key = this.track.checked ? p.id + "/" + this.seconds : "";
    if (this.key !== key) {
      this.controller?.abort();
      this.controller = undefined;
      this.key = key;
      this.fixes = [];
      this.through = this.full = 0;
      this.route.setLatLngs([]);
      this.message.textContent = "";
    }
    if (!key || this.controller) return;
    const to = this.now + 1,
      span = this.seconds * 1000,
      from = to - span,
      width = Math.ceil(span / 1000);
    const reload = !this.full || to - this.full > 300000 || to < this.through;
    if (reload || this.lastFix !== p.at) {
      const start = reload
        ? from
        : Math.max(from, Math.floor((this.through - 6000) / width) * width);
      const controller = new AbortController();
      this.controller = controller;
      const timer = setTimeout(() => controller.abort(), 20000);
      try {
        const res = await fetch(
          "/api/v1/track?" +
            new URLSearchParams({
              node: p.id,
              from: String(start),
              to: String(to),
              width: String(width),
            }),
          { signal: controller.signal },
        );
        if (!res.ok) throw Error();
        const data: Fix[] = await res.json();
        if (this.controller !== controller) return;
        this.fixes = [
          ...this.fixes.filter((f) => f.at < start && f.at >= from),
          ...data,
        ];
        this.through = to;
        this.lastFix = p.at!;
        if (reload) this.full = to;
      } catch {
        if (this.controller === controller)
          this.message.textContent = "Path unavailable.";
        return;
      } finally {
        clearTimeout(timer);
        if (this.controller === controller) this.controller = undefined;
      }
    }
    this.fixes = this.fixes.filter((f) => f.at >= from);
    const segments: L.LatLngTuple[][] = [];
    let prev: Fix | undefined;
    for (const f of this.fixes) {
      if (
        !prev ||
        f.break ||
        f.session !== prev.session ||
        f.at - prev.at > Math.max(p.ttl, 2 * width) ||
        Math.abs(f.lon - prev.lon) > 180
      )
        segments.push([]);
      const segment = segments[segments.length - 1];
      if (!segment.length || prev?.lat !== f.lat || prev?.lon !== f.lon)
        segment.push([f.lat, f.lon]);
      prev = f;
    }
    this.route.setLatLngs(segments);
    this.message.textContent = segments.some((s) => s.length > 1)
      ? "Path for selected history range"
      : "No continuous path in this range.";
  }
  remove() {
    this.controller?.abort();
    this.controller = undefined;
    this.resize.disconnect();
    this.map.remove();
  }
}
