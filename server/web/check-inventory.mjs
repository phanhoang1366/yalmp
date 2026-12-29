// Exercise the built dashboard entirely against synthetic, in-memory data.
import { chromium } from "playwright-core";
import { strict as assert } from "node:assert";
import { fileURLToPath } from "node:url";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { scenario } from "./warning-fixtures.mjs";

const origin = "https://overview.example.test";
function inventory() {
  const { sites, warnings, east, west } = scenario();
  const now = warnings.now;
  east.name = "East embankment";
  west.name = "West cutting";
  sites.sites[0].name = east.name;
  sites.sites[1].name = west.name;
  sites.sites[0].nodes.push({ id: "phone-typo", role: "stationary" });
  sites.assessments["phone-typo"] = {
    connectivity: "Unknown",
    movement: { state: "no_readings" },
    preflight: {
      discovered: false,
      readiness: "undiscovered",
      baseline: "unknown",
      inputs: {},
      capabilities: null,
    },
  };
  sites.sites[1].nodes.push({ id: "west-02" });
  sites.assessments["west-02"] = {
    eligible: false,
    connectivity: "Reporting",
    movement: { state: "unsupported" },
  };
  west.summary = { ...west.summary, maintenance: 1, eligible: 1 };
  sites.summaries.west = west.summary;
  const reading = (data, ago = 2000) => ({
    data,
    at: now - ago,
    seen: now - ago,
    stale: false,
    ttl_ms: 15000,
    mode: "stationary",
    session: "demo",
  });
  const motion = () =>
    reading({ peak_g: 0.009, rms_g: 0.005, valid: true }, 1000);
  const node = (node, state, latest, extra = {}) => ({
    node,
    site: "east",
    state,
    last_seen: now - 2000,
    last_valid: {},
    latest,
    ...extra,
  });
  const env = reading({
    temperature_c: 13.13,
    humidity_percent: 75.8,
    soil_raw: 1189,
    rain_raw: 2100,
  });
  env.soil = {
    quality: "good",
    filtered: 1189,
    range: { status: "beyond_wet_reference", clamped: true, input_adc: 1189 },
  };
  const profile = {
    version: 1,
    provisional: true,
    reference: "air_water",
    dry_adc: 3260,
    wet_adc: 1270,
    method: "linear",
    effective_at: "2026-01-01T00:00:00Z",
  };
  env.derived = {
    soil_relative_percent: { value: 100, out_of_range: true, profile },
    rain_state: { value: "Wet", profile },
  };
  const nodes = [
    node(
      "weather-01",
      "Unverified",
      {
        ENV: {
          ...reading({
            temperature_c: 18.8,
            humidity_percent: null,
            soil_raw: 2482,
          }),
          fields: { soil_raw: { value: 2482, at: now - 30000, age_ms: 12000 } },
          field_stale: { soil_raw: true },
        },
      },
      { meta: { capabilities: { accelerometer: false } } },
    ),
    node(
      "west-02",
      "Reporting",
      { MOT: motion(), ENV: reading({ pressure_hpa: 1010.15 }) },
      {
        maintenance: {
          id: 1,
          started_at: now - 30000,
          expires_at: now + 3600000,
        },
      },
    ),
    node(
      "west-01",
      "Disconnected",
      {
        MOT: { ...motion(), stale: true, at: now - 7200000 },
        ENV: {
          ...reading({ temperature_c: 15.12, rain_raw: 2990 }, 7200000),
          stale: true,
        },
      },
      { last_seen: now - 7200000, installation: [0.002, 0.003] },
    ),
    node(
      "probe-01",
      "Reporting",
      { MOT: motion(), ENV: reading({ pressure_hpa: 1018.58 }) },
      { meta: { display_name: "Upper platform" } },
    ),
    node("duo-s-01", "Reporting", {
      MOT: motion(),
      ENV: env,
      POS: reading({
        valid: true,
        latitude_deg: 0.001,
        longitude_deg: 0.002,
        horizontal_accuracy_m: 5,
      }),
    }),
  ];
  return { nodes, sites, warnings, now };
}
const browser = await chromium.launch({ channel: "chrome", headless: true });
const sizes = [
  [1440, 900],
  [1024, 768],
  [768, 1024],
  [390, 844],
  [375, 667],
  [320, 568],
];
try {
  for (const [width, height] of sizes)
    for (const colorScheme of ["light", "dark"]) {
      const mobile = width <= 760;
      const page = await browser.newPage({
        viewport: { width, height },
        hasTouch: mobile,
        colorScheme,
        timezoneId: "Asia/Ho_Chi_Minh",
      });
      page.setDefaultTimeout(6000);
      const data = inventory(),
        errors = [];
      const { now, nodes, sites, warnings } = data;
      page.on("pageerror", (e) => {
        errors.push(e.message);
        console.error(e);
      });
      const system = {
        now,
        mqtt: true,
        sites_configured: true,
        maps: { tiles: origin + "/tiles/{z}/{x}/{y}.png", credit: "" },
      };
      let calls = 0;
      await page.route("**/*", async (route) => {
        const url = new URL(route.request().url());
        if (url.origin !== origin) return route.abort();
        const path = url.pathname;
        if (path === "/" || /^\/assets\/[a-zA-Z0-9_.-]+$/.test(path))
          return route.fulfill({
            path: fileURLToPath(
              new URL(
                "dist" + (path === "/" ? "/index.html" : path),
                import.meta.url,
              ),
            ),
          });
        if (path.startsWith("/tiles/"))
          return route.fulfill({
            contentType: "image/svg+xml",
            body: '<svg xmlns="http://www.w3.org/2000/svg" width="256" height="256"/>',
          });
        if (route.request().method() !== "GET") errors.push("Unexpected write");
        const name = path.slice("/api/v1/".length);
        if (name === "nodes" || name === "sites") calls++;
        const responses = {
          system,
          nodes: data.nodes,
          sites,
          warnings,
          events: [
            {
              node: "west-01",
              at: now - 7200000,
              peak_g: 0.11,
              impacts: 1,
              vibrations: 0,
            },
          ],
        };
        return route.fulfill({ json: responses[name] ?? [] });
      });
      const refresh = async () => {
        const done = page.waitForResponse(origin + "/api/v1/sites");
        await page.evaluate(() =>
          document.dispatchEvent(new Event("visibilitychange")),
        );
        await done;
        await page.evaluate(
          () =>
            new Promise((resolve) =>
              requestAnimationFrame(() => requestAnimationFrame(resolve)),
            ),
        );
      };
      const toggle = page.locator("#filterToggle"),
        panel = page.locator("#nodeFilters"),
        search = page.locator("#nodeSearch");
      const rowIDs = () =>
        page
          .locator("#nodes .nodeRow:visible td:first-child a")
          .allTextContents();
      const eastToggle = page.locator("#nodes .foldSite").first();
      const sitesBox = page.locator("#filterSites");
      const status = page.locator("#filterStatus");
      const reset = () =>
        panel.getByRole("button", { name: "Reset filters" }).click();
      const done = () => page.locator("#filterDone").click();
      const click = async (target) => (mobile ? target.tap() : target.click());
      const checkWidth = async (label) => {
        assert.deepEqual(errors, []);
        const overflow = await page.evaluate(() =>
          [
            ...document.querySelectorAll(
              "html,nav,#nodes,#nodes td,#nodes th,#nodeFilters,.filterOptions",
            ),
          ]
            .filter((x) => x.clientWidth && x.scrollWidth > x.clientWidth + 1)
            .map((x) => [x.tagName, x.id, x.scrollWidth, x.clientWidth]),
        );
        assert.deepEqual(overflow, [], width + " " + label);
      };
      const snapshot = async (label) => {
        await checkWidth(label);
        // Let the touch highlight fade before capturing the sheet.
        if (mobile && label === "filters") await page.waitForTimeout(300);
        await page.screenshot({
          path: join(
            tmpdir(),
            `sw-overview-${width}-${colorScheme}-${label}.png`,
          ),
        });
      };
      await page.goto(origin + "/");
      await eastToggle.waitFor();
      await page.locator("#sites .WATCH").first().waitFor();
      const names = [
        "duo-s-01",
        "probe-01",
        "west-01",
        "west-02",
        "weather-01",
      ];
      assert.deepEqual(await rowIDs(), names);
      assert.equal(await page.locator("#nodes .siteGroup a").count(), 2);
      assert.equal(
        await page.locator("#nodes .siteGroup a").first().getAttribute("href"),
        "#site/east",
      );
      const all = await page.locator("#nodes").innerText();
      const weather = page.locator("#nodes .nodeRow").last();
      assert.match(await weather.innerText(), /Humidity\s+Invalid/);
      assert.match(await weather.innerText(), /Stale/);
      assert(
        await weather
          .locator(`.readingAge [data-time="${now - 42000}"]`)
          .isVisible(),
      );
      const originalWarning = await page.locator("#sites").innerText();
      assert.match(
        originalWarning,
        /2 of 3 configured members discovered · Check phone-typo/,
      );
      assert.doesNotMatch(all, /phone-typo/);
      for (const s of [
        "13.1 °C",
        "75.8% RH",
        "Beyond wet reference",
        "Provisional",
        "Invalid",
        "Unsupported",
        "Stale",
        "2482 ADC",
        "Maintenance until",
        "Disconnected",
        "Unverified",
      ])
        assert(all.includes(s), s);
      await snapshot("nodes");
      await click(eastToggle);
      assert.deepEqual(await rowIDs(), names.slice(2));
      assert.equal(await page.locator("#sites").innerText(), originalWarning);
      await click(toggle);
      assert.equal(
        await search.evaluate((e) => e === document.activeElement),
        !mobile,
      );
      assert.equal(await panel.evaluate((e) => e.matches(":modal")), mobile);
      const bounds = await panel.boundingBox();
      assert(
        bounds.x >= 0 &&
          bounds.y >= 0 &&
          bounds.x + bounds.width <= width + 1 &&
          bounds.y + bounds.height <= height + 1,
      );
      await snapshot("filters");
      if (!mobile) {
        await page.keyboard.press("Tab");
        assert(
          await sitesBox
            .getByLabel("All sites")
            .evaluate((e) => e === document.activeElement),
        );
        await click(toggle);
        assert(await panel.isHidden());
        await click(toggle);
      }
      const before = calls;
      await search.fill("  EAST embankMENT  ");
      assert.deepEqual(await rowIDs(), names.slice(0, 2));
      assert.equal(await toggle.innerText(), "Filter (1)");
      assert.equal(calls, before);
      await search.fill("upper");
      assert.deepEqual(await rowIDs(), ["probe-01"]);
      await search.fill("WEST");
      await sitesBox.getByLabel("Unassigned", { exact: false }).uncheck();
      await status.getByLabel("Maintenance", { exact: true }).uncheck();
      assert.deepEqual(await rowIDs(), ["west-01"]);
      assert.equal(await toggle.innerText(), "Filter (3)");
      assert.match(
        await page.locator("#filterSummary").innerText(),
        /Showing 1 of 5 nodes/,
      );
      assert.match(
        await page.locator("#nodes .siteGroup:visible").innerText(),
        /2 nodes.*0 of 1 eligible reporting.*1 in maintenance/,
      );
      await search.focus();
      await search.evaluate((e) => e.setSelectionRange(1, 3));
      await refresh();
      assert.deepEqual(
        await search.evaluate((e) => [
          e === document.activeElement,
          e.selectionStart,
          e.selectionEnd,
        ]),
        [true, 1, 3],
      );
      await page.keyboard.press("Escape");
      assert(await panel.isHidden());
      assert(await toggle.evaluate((e) => e === document.activeElement));
      assert(await page.locator("#sites .WATCH").isVisible());
      assert.equal(await page.locator("#sites").innerText(), originalWarning);
      await snapshot("filtered");
      assert.match(await page.locator("#events").innerText(), /Impact/);
      assert.equal(
        await page
          .locator("#overviewChart select")
          .first()
          .locator("option")
          .count(),
        4,
      );
      await click(toggle);
      await reset();
      assert.deepEqual(await rowIDs(), names.slice(2));
      await search.fill("DUO-s");
      await done();
      await click(eastToggle);
      await refresh();
      assert.deepEqual(await rowIDs(), []);
      await click(eastToggle);
      await click(page.locator("#nodes a[href='#node/duo-s-01']"));
      await page.locator("#current table").waitFor();
      await page.locator("nav a[href='#overview']").click();
      await eastToggle.waitFor();
      assert.deepEqual(await rowIDs(), ["duo-s-01"]);
      await page.reload();
      await eastToggle.waitFor();
      assert.deepEqual(await rowIDs(), ["duo-s-01"]);
      await click(toggle);
      await search.fill("");
      assert.deepEqual(await rowIDs(), names.slice(2));
      await sitesBox.getByLabel("All sites").uncheck();
      assert.match(
        await page.locator("#filterSummary").innerText(),
        /No nodes match/,
      );
      assert.equal(await sitesBox.locator("input").count(), 4);
      await reset();
      await status.getByLabel("All statuses").uncheck();
      assert.deepEqual(await rowIDs(), []);
      await status.getByLabel("Reporting").check();
      assert.deepEqual(await rowIDs(), names.slice(0, 2));
      await reset();
      await search.fill("<img src=x>");
      assert.deepEqual(await rowIDs(), []);
      await done();
      await page.locator("#filterSummary button").click();
      assert.equal(await toggle.innerText(), "Filter");
      await click(toggle);
      if (mobile) await page.touchscreen.tap(2, 2);
      else
        await page
          .locator("#inventoryBar h1")
          .click({ position: { x: 5, y: 5 } });
      assert(await panel.isHidden());
      if (width === 1440 || width === 375) {
        await click(page.locator("#inventorySwitch"));
        await page.locator("#mapInventory .mapLinks a").first().waitFor();
        assert.equal(
          await page.locator("#mapInventory .mapLinks a").count(),
          2,
        );
        const canvas = await page.locator("#mapInventory .map").elementHandle();
        await click(toggle);
        await search.fill("duo");
        assert.equal(
          await page.locator("#mapInventory .mapLinks a").count(),
          1,
        );
        await search.fill("probe");
        assert.equal(
          await page.locator("#mapInventory .mapLinks a").count(),
          0,
        );
        await done();
        await page
          .getByText("No matching nodes have usable positions.")
          .waitFor();
        await refresh();
        assert(await canvas.evaluate((e) => e.isConnected));
        await click(toggle);
        await search.fill("duo");
        assert(await canvas.isVisible());
        assert.equal(
          await page.locator("#mapInventory .mapLinks a").count(),
          1,
        );
        await search.fill("probe");
        await done();
        await click(page.locator("#inventorySwitch"));
        assert.deepEqual(await rowIDs(), ["probe-01"]);
        await click(toggle);
        await reset();
        await done();
        data.nodes = nodes.slice(1);
        await refresh();
        assert.equal(await page.locator("#nodes .siteGroup").count(), 2);
        data.nodes.push({ ...nodes[0], node: "late-node" });
        sites.sites.push({
          id: "north",
          name: "Far bank",
          nodes: [{ id: "late-node" }],
        });
        sites.assessments["late-node"] = sites.assessments["west-02"];
        sites.summaries.north = {
          eligible: 0,
          reporting: 0,
          maintenance: 1,
          state: "paused",
        };
        data.nodes.at(-1).maintenance = { id: 2, expires_at: null };
        await refresh();
        assert((await rowIDs()).includes("late-node"));
        assert.match(
          await page.locator("#nodes").innerText(),
          /0 eligible · 1 in maintenance/,
        );
        await click(toggle);
        await search.fill("nOrTh");
        assert.deepEqual(await rowIDs(), ["late-node"]);
        await reset();
        await done();
        sites.sites[0].name = "Renamed embankment";
        sites.sites.pop();
        delete sites.summaries.north;
        sites.summaries.east.maintenance = 1;
        sites.sites[0].nodes.push({ id: "late-node" });
        await refresh();
        assert(!(await rowIDs()).includes("late-node"));
        assert.equal(
          await page.locator("#nodes a[href='#site/east']").innerText(),
          "Renamed embankment",
        );
        await page
          .locator("#nodes a[href='#site/east']")
          .locator("..")
          .locator("button")
          .click();
        assert((await rowIDs()).includes("late-node"));
      }
      if (width === 320 || width === 1024) {
        // Long IDs and enough sites to scroll the choices independently.
        for (let i = 0; i < 16; i++) {
          const id = "test" + i;
          const node = id + "-".repeat(54);
          data.nodes.push({ ...nodes[0], node });
          sites.sites.push({
            id,
            name: "Embankment".repeat(7) + " " + i,
            nodes: [{ id: node }],
          });
          sites.summaries[id] = {
            eligible: 1,
            reporting: 0,
            maintenance: 0,
            state: "available",
          };
          sites.assessments[node] = sites.assessments["probe-01"];
        }
        await refresh();
        await checkWidth("long names");
        await page.evaluate(() => window.scrollTo(0, 60));
        await click(toggle);
        await checkWidth("long names, panel open");
        const list = panel.locator(".filterOptions");
        const scroll = await list.evaluate((e) => (e.scrollTop = 200));
        await refresh();
        assert.equal(await list.evaluate((e) => e.scrollTop), scroll);
        await done();
        assert.equal(await page.evaluate(() => scrollY), 60);
        await page.evaluate(() => {
          sessionStorage.setItem(
            "slopewatch.nodeFilters",
            JSON.stringify({ sites: ["removed"], status: 37 }),
          );
          localStorage.setItem("slopewatch.collapsedSites", "broken");
        });
        await page.reload();
        await eastToggle.waitFor();
        assert.equal((await rowIDs()).length, data.nodes.length);
        await page.addInitScript(() => {
          for (const key of ["localStorage", "sessionStorage"])
            Object.defineProperty(window, key, {
              get() {
                throw new DOMException("Disabled", "SecurityError");
              },
            });
        });
        await page.reload();
        await eastToggle.waitFor();
        await click(eastToggle);
        await click(toggle);
        await search.fill("test15");
        assert.equal((await rowIDs()).length, 1);
        if (mobile) {
          // Model a reduced viewport while typing. Native keyboard behavior still needs a device.
          await page.setViewportSize({ width, height: 290 });
          await page.waitForFunction(
            () =>
              document.getElementById("nodeFilters").getBoundingClientRect()
                .bottom <=
              innerHeight + 1,
          );
          const actions = await panel.locator(".filterActions").boundingBox();
          assert(actions.y > 0 && actions.y + actions.height <= 291);
          assert(
            (await panel.locator(".filterOptions").boundingBox()).height >= 44,
          );
          await page.setViewportSize({ width, height });
        }
        await done();
      }
      assert.deepEqual(errors, []);
      await page.close();
      console.log(width, colorScheme, "passed");
    }
} finally {
  await browser.close();
}
