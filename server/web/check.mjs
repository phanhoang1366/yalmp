import { chromium } from "playwright-core";
import { strict as assert } from "node:assert";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { delivery } from "./warning-fixtures.mjs";
const browser = await chromium.launch({ channel: "chrome", headless: true });
try {
  for (const width of [1200, 375])
    for (const colorScheme of ["light", "dark"]) {
      const page = await browser.newPage({
        viewport: { width, height: width === 375 ? 667 : 800 },
        colorScheme,
        timezoneId: width === 375 ? "Asia/Ho_Chi_Minh" : "America/New_York",
        hasTouch: width === 375,
      });
      const errors = [];
      let tiles = 0,
        polls = 0,
        historyQueries = 0;
      page.on("request", (r) => {
        if (r.url().includes("/history?")) historyQueries++;
      });
      await page.route("https://tile.openstreetmap.org/**", (route) => {
        tiles++;
        return route.abort();
      });
      page.setDefaultTimeout(12000);
      page.on("pageerror", (e) => errors.push(e));
      let mode = "loading";
      let resume;
      const pending = new Promise((resolve) => (resume = resolve));
      await page.route("**/api/v1/system", async (route) => {
        const response = await route.fetch();
        const json = await response.json();
        assert.deepEqual(json.delivery.streams, []);
        json.delivery = delivery(json.now);
        return route.fulfill({ response, json });
      });
      await page.route("**/api/v1/nodes", async (route) => {
        if (mode === "loading") await pending;
        if (mode === "error") return route.abort();
        if (mode === "empty") return route.fulfill({ json: [] });
        const response = await route.fetch();
        const nodes = await response.json();
        polls++;
        nodes.find((n) => n.node === "duo-s-01").installation = [0.001, 0.002];
        const phone = nodes.find((n) => n.node === "iphone6s-01");
        phone.latest.HEALTH.data.environment_stale = true;
        phone.latest.HEALTH.data.foreground_absence_s = 1126.264;
        phone.latest.HEALTH.data.last_pressure_age_s = 0.4869;
        phone.latest.ENV.at = Date.now() - 6000;
        phone.latest.ENV.stale = false;
        phone.latest.ENV.fields.pressure_hpa.at = phone.latest.ENV.at;
        phone.latest.ENV.field_stale.pressure_hpa = false;
        return route.fulfill({ response, json: nodes });
      });
      await page.goto(process.env.SW_URL || "http://127.0.0.1:18081/");
      await page.getByText("Loading readings…").waitFor();
      mode = "normal";
      resume();
      await page
        .locator("#nodes")
        .getByText("Disconnected", { exact: true })
        .first()
        .waitFor();
      await page
        .locator("#nodes")
        .getByText("Stale", { exact: true })
        .first()
        .waitFor();
      const phoneRow = await page
        .locator("#nodes tr")
        .filter({ hasText: "iphone6s-01" })
        .innerText();
      assert.match(phoneRow, /Current/);
      assert.doesNotMatch(phoneRow, /Environment stale/);
      async function check(view) {
        assert(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth,
          ),
          view,
        );
        await page.screenshot({
          path: join(
            tmpdir(),
            "slope-" + width + "-" + colorScheme + "-" + view + ".png",
          ),
        });
      }
      await page
        .locator("#overviewChart path.rms")
        .waitFor({ state: "attached" });
      await page
        .getByText("3 impacts · Vibration started", { exact: true })
        .waitFor();
      const age = page.locator("#nodes .age").first();
      await age.click();
      assert(!(await age.innerText()).includes("ago"));
      await check("overview");
      assert.equal(tiles, 0);
      const overview = page.locator("#overviewChart");
      await overview.getByText("Compare nodes").click();
      await overview.locator("fieldset input").first().uncheck();
      await overview.locator("fieldset input").last().check();
      await overview
        .locator('path.series1[fill="none"]')
        .waitFor({ state: "attached" });
      await overview.getByText(/sample time/).waitFor();
      const line = await overview
        .locator('path.series0[fill="none"]')
        .getAttribute("d");
      assert(line.includes("L") && line.split("M").length >= 3);
      await overview.locator(".plot").press("ArrowRight");
      for (const id of ["duo-s-01", "iphone6s-01"])
        assert((await overview.locator("output").innerText()).includes(id));
      await check("compare");
      if (process.env.SW_SITES) {
        await page.locator("#sites").getByText("Experimental slope").waitFor();
        const metric = overview.locator("select").nth(1);
        await metric.selectOption("inclination_deg");
        await overview
          .locator('path.series1[fill="none"]')
          .waitFor({ state: "attached" });
        await check("inclination");
        await metric.selectOption("peak_g");
        await overview
          .locator('path.series1[fill="none"]')
          .waitFor({ state: "attached" });
      }
      await page.locator("#inventorySwitch").click();
      await page.locator("#mapInventory .tileError").waitFor();
      assert(tiles > 0);
      assert(
        await page
          .locator("#mapInventory .leaflet-tooltip")
          .first()
          .evaluate((e) => e.clientWidth > 55),
      );
      assert.equal(await page.locator(".mapLinks a").count(), 3);
      await page.locator("#mapInventory .leaflet-control-zoom-out").click();
      await page.waitForTimeout(500);
      const zoom = await page
        .locator("#mapInventory .leaflet-tile")
        .first()
        .getAttribute("src");
      const start = polls,
        initial = historyQueries;
      await page.waitForResponse("**/api/v1/events");
      if (width === 1200 && colorScheme === "light") {
        for (let i = 0; i < 25; i++) {
          const polled = page.waitForResponse("**/api/v1/events");
          await page.evaluate(() =>
            document.dispatchEvent(new Event("visibilitychange")),
          );
          await polled;
          await page.waitForTimeout(80);
        }
        assert.equal(historyQueries, initial);
        assert.equal(await page.locator(".leaflet-container").count(), 1);
        assert.equal(await page.locator(".leaflet-tooltip").count(), 3);
      }
      assert(polls >= start);
      assert.equal(await overview.locator("fieldset input:checked").count(), 2);
      assert.equal(
        await page
          .locator("#mapInventory .leaflet-tile")
          .first()
          .getAttribute("src"),
        zoom,
      );
      await check("map");
      await page.locator("#inventorySwitch").click();
      assert.equal(await page.locator(".leaflet-container").count(), 0);
      await page
        .getByRole("link", { name: "demo", exact: true })
        .first()
        .click();
      const svg = page.locator("#history svg");
      await svg.waitFor();
      await check("detail");
      await svg.scrollIntoViewIfNeeded();
      await page.locator("#history input").check();
      await page.locator("#history .plot").press("ArrowRight");
      assert.doesNotMatch(
        await page.locator("#history output").innerText(),
        / UTC /,
      );
      if (width === 375) await svg.tap();
      else await svg.hover();
      assert.match(
        await page.locator("#history output").innerText(),
        /Peak|RMS/,
      );
      assert.equal(await page.locator("#history .exports a").count(), 2);
      assert.equal(await page.locator("#history .vibration").count(), 1);
      await check("plot");
      await page.locator("#history select").last().selectOption("300");
      await svg.waitFor();
      await page.locator("#station").selectOption("duo-s-01");
      const timing = page.locator("#diag-Telemetry-delivery");
      await timing.locator("summary").click();
      await timing.getByText(/remains in history/).waitFor();
      assert.match(await timing.innerText(), /2.31 s · 2 s limit/);
      assert.match(await timing.innerText(), /3 of 300 late/);
      assert.match(await timing.innerText(), /-120 ms/);
      await check("delivery");
      await page.locator("#station").selectOption("iphone6s-01");
      await page
        .getByText("Background monitoring", { exact: true })
        .first()
        .waitFor();
      await page.locator("#diag-Motion-acquisition summary").click();
      await page.getByText("99.88 Hz").waitFor();
      assert.match(
        await page.locator("#diagnostics").textContent(),
        /18 min 46 s/,
      );
      assert.match(await page.locator("#diagnostics").textContent(), /487 ms/);
      await check("diagnostics");
      await page.locator("#location button").first().click();
      await page.getByText("Show path", { exact: true }).click();
      await page.getByText("Path for selected history range").waitFor();
      await check("path");
      await page.locator("#station").selectOption("bridge-gps");
      await page
        .locator("#location")
        .getByText(/Altitude 25.5 m/)
        .waitFor();
      assert.doesNotMatch(
        await page.locator("#location").innerText(),
        /Accuracy/,
      );
      assert.match(await page.locator("#current").innerText(), /Satellites/);
      await page.locator("#diag-Location summary").click();
      assert.match(
        await page.locator("#diag-Location").innerText(),
        /Fix available\s+No/,
      );
      await page.locator("#history select").nth(1).selectOption("hdop");
      await page.locator("#history svg").waitFor();
      await page.locator("#location button").first().click();
      await page.locator("#location .map").waitFor();
      await page
        .locator('#location .leaflet-overlay-pane path:not([fill="none"])')
        .waitFor();
      assert.equal(
        await page
          .locator('#location .leaflet-overlay-pane path:not([fill="none"])')
          .count(),
        1,
      );
      await check("gateway-gps");
      await page.locator("#station").selectOption("duo-s-01");
      await page.getByText(/Configured installation/).waitFor();
      if (process.env.SW_CALIBRATION) {
        assert.match(
          await page.locator("#current").innerText(),
          /Relative soil moisture/,
        );
        assert.match(
          await page.locator("#current").innerText(),
          /100\.0 % Beyond wet reference/,
        );
        await page.locator("#diag-Calibration summary").click();
        assert.match(
          await page.locator("#diag-Calibration").innerText(),
          /Provisional/,
        );
        const channel = page.locator("#history select").nth(1);
        if (process.env.SW_SITES) {
          await page
            .locator("#assessment")
            .getByText("Reference roll / pitch")
            .waitFor();
          await channel.selectOption("inclination_deg");
          await page.locator("#history svg").waitFor();
          assert(await page.locator("#history .exports").isHidden());
          await page.locator("#assessment").scrollIntoViewIfNeeded();
          await check("reference");
        }
        await channel.selectOption("rain_state");
        await svg.waitFor();
        assert.match(
          await svg.innerText().catch(() => svg.textContent()),
          /Dry/,
        );
        assert.match(
          await svg.locator("path").first().getAttribute("d"),
          /H.*V/,
        );
        await svg.scrollIntoViewIfNeeded();
        await check("rain");
        await channel.selectOption("soil_relative_percent");
        await svg.waitFor();
        assert.match(await svg.textContent(), /100%/);
        await check("soil");
        await channel.selectOption("rain_raw");
        await svg.waitFor();
      }
      await page.locator("#location button").first().click();
      await page.locator("#location .map").waitFor();
      assert(!(await page.getByText("Show path", { exact: true }).isVisible()));
      for (const [id, source, measurement] of [
        ["bench-a", "ESP32", "Temperature"],
        ["bench-b", "ESP32", "Soil ADC — raw"],
        ["handset-a", "Android", "Ambient light"],
        ["handset-b", "Android", "Battery"],
        ["bench-c", "weather.v2", "Humidity"],
      ]) {
        await page.locator("#station").selectOption(id);
        await page
          .locator("#diag-Device")
          .getByText(source, { exact: true })
          .first()
          .waitFor();
        await page
          .locator("#current")
          .getByText(measurement, { exact: true })
          .first()
          .waitFor();
        const labels = await page
          .locator("#history select")
          .nth(1)
          .textContent();
        if (id === "bench-a")
          assert.doesNotMatch(labels, /Roll|Peak|Pressure|Soil/);
        if (id === "bench-b") {
          const field = page.locator("#history select").nth(1);
          await page.locator("#history select").last().selectOption("900");
          assert.doesNotMatch(labels, /Relative soil/);
          await field.selectOption("soil_raw");
          await svg.locator("path.soilRaw").waitFor();
          await field.selectOption("soil_filtered");
          await svg.locator("path.soilFiltered").waitFor();
          await field.selectOption("soil_compare");
          await svg.locator("path.soilRaw").waitFor();
          await svg.locator("path.soilFiltered").waitFor();
          // Polling replaces the SVG. Scroll its persistent container.
          const plot = page.locator("#history .plot");
          await plot.scrollIntoViewIfNeeded();
          // The synthetic spike is the lowest ADC point in the path.
          const path = await svg.locator("path.soilRaw").getAttribute("d");
          const spike = [...path.matchAll(/[ML]([\d.]+) ([\d.]+)/g)].sort(
            (a, b) => +b[2] - +a[2],
          )[0];
          // Neighbouring observations are only 1.5 CSS pixels apart on
          // mobile. Round once, after including the fractional page margin.
          const bounds = await plot.boundingBox();
          const x = Math.round(bounds.x + Number(spike[1]));
          if (width === 375) await page.touchscreen.tap(x, bounds.y + 100);
          else await page.mouse.move(x, bounds.y + 100);
          assert.match(
            await page.locator("#history output").innerText(),
            /Raw 1976 counts · Calibration unavailable.*Filtered 2455 counts · Calibration unavailable/,
          );
          await plot.press("Escape");
          for (let i = 0; i < 7; i++) await plot.press("ArrowRight");
          assert.match(
            await page.locator("#history output").innerText(),
            /Raw 1976 counts.*Filtered 2455 counts.*− filtered -479 counts/,
          );
          assert.match(
            await page.locator("#history .legend").innerText(),
            /Raw.*Filtered/,
          );
          await check("soil-compare");
          await page.locator("#diag-Soil-signal summary").click();
          assert.match(
            await page.locator("#diag-Soil-signal").innerText(),
            /5 of 5/,
          );
        }
        if (id === "handset-a") {
          assert.doesNotMatch(labels, /Pressure/);
          await page
            .locator("#history select")
            .nth(1)
            .selectOption("light_lux");
          await svg.waitFor();
          await page.locator("#current").scrollIntoViewIfNeeded();
          await check("android");
        }
      }
      if (process.env.SW_SITES) {
        await page
          .getByRole("link", { name: "Site assessment", exact: true })
          .click();
        await page
          .locator("#decision")
          .getByText(/Experimental monitoring/)
          .waitFor();
        await page.locator("#contributions table").waitFor();
        await page.locator("#sitePlot svg").waitFor();
        await page.locator("#members a").first().waitFor();
        await check("live-site");
      }
      await page.getByRole("link", { name: "System", exact: true }).click();
      await page.getByText("Write failures").waitFor();
      await page.getByText("Missing source", { exact: true }).waitFor();
      await page.getByText("Invalid or conflicting source in packet").waitFor();
      await check("system");
      await page.getByRole("link", { name: "Overview", exact: true }).click();
      mode = "error";
      await page
        .locator("#warning")
        .filter({ hasText: /Server unavailable/ })
        .waitFor();
      assert(
        await page
          .locator("#nodes")
          .innerText()
          .then((s) => s.includes("duo-s-01")),
      );
      mode = "empty";
      await page.getByText("No nodes have reported.").waitFor();
      assert.deepEqual(errors, []);
      console.log(width, colorScheme, "passed", tmpdir());
      await page.close();
    }
} finally {
  await browser.close();
}
