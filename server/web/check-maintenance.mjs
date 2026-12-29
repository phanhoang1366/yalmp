import { chromium } from "playwright-core";
import { strict as assert } from "node:assert";
import { request } from "node:http";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { checkExperiments } from "./check-experiments.mjs";

// Isolated synthetic preview only. Simulate the authenticated Nginx hop
// outside the page. Never include the proxy secret in a page or asset.
const origin = "https://monitor.example.test";
const { SW_URL, SW_ADMIN_ORIGIN, SW_PROXY_SECRET, SW_DEMO, SW_DB } =
  process.env;
assert(
  SW_DEMO && SW_DEMO === SW_DB && SW_ADMIN_ORIGIN === origin && SW_PROXY_SECRET,
);
assert(/^http:\/\/127\.0\.0\.1:\d+\/$/.test(SW_URL));
const browser = await chromium.launch({ channel: "chrome", headless: true });
try {
  for (const width of [1200, 375])
    for (const colorScheme of ["light", "dark"]) {
      const page = await browser.newPage({
        viewport: { width, height: width === 375 ? 730 : 850 },
        colorScheme,
        timezoneId: "Asia/Ho_Chi_Minh",
      });
      const errors = [];
      page.on("pageerror", (e) => errors.push(e));
      page.setDefaultTimeout(8000);
      let user = "viewer";
      await page.route("**/*", async (route) => {
        const req = route.request(),
          u = new URL(req.url());
        if (u.origin !== origin) return route.abort();
        const incoming = await req.allHeaders();
        const headers = {
          host: u.host,
          "x-slopewatch-user": user,
          "x-slopewatch-proxy": SW_PROXY_SECRET,
        };
        for (const k of [
          "origin",
          "sec-fetch-site",
          "content-type",
          "x-slopewatch-action",
          "if-match",
        ])
          if (incoming[k]) headers[k] = incoming[k];
        const result = await new Promise((resolve, reject) => {
          const proxy = request(
            SW_URL + u.pathname.slice(1) + u.search,
            { method: req.method(), headers },
            (res) => {
              const body = [];
              res.on("data", (part) => body.push(part));
              res.on("end", () =>
                resolve({
                  status: res.statusCode,
                  contentType: res.headers["content-type"],
                  body: Buffer.concat(body),
                }),
              );
            },
          );
          proxy.on("error", reject);
          proxy.end(req.postDataBuffer());
        });
        await route.fulfill(result);
      });
      const management = page.locator("#management");
      const check = async (label) => {
        assert(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth,
          ),
          label,
        );
        await page.screenshot({
          path: join(tmpdir(), `sw-${label}-${width}-${colorScheme}.png`),
        });
      };
      await page.goto(origin + "/#node/duo-s-01");
      await page.locator("#current table").waitFor();
      assert(await management.isHidden());
      await page.locator("nav a[href='#experiments']").click();
      await page
        .locator("#expIntro")
        .getByText(/Read only/)
        .waitFor();
      assert.equal(await page.locator("#expStart").count(), 0);
      user = "operator";
      await page.reload();
      if (process.env.SW_NOTIFICATION_MODE === "dry-run") {
        await page.goto(origin + "/#system");
        await page.getByText("Record test preview", { exact: true }).waitFor();
        if (width === 1200 && colorScheme === "light") {
          await page.locator("#testNotification").click();
          await page
            .locator("#notificationResult")
            .getByText(/Test #\d+ · Local preview/)
            .waitFor();
          assert(await page.locator("#testNotification").isDisabled());
        }
        await page.locator("#notifications summary").first().click();
        await page
          .locator("#notifications")
          .getByText("Test notification", { exact: true })
          .first()
          .waitFor();
        assert.match(
          await page
            .locator('#notifications [data-key^="delivery-"] small')
            .first()
            .textContent(),
          /^#\d+/,
        );
        await check("local-notifications");
      }
      await checkExperiments(
        page,
        origin,
        check,
        width === 1200 && colorScheme === "light",
      );
      await page.goto(origin + "/#node/duo-s-01");
      await page.reload();
      const start = management.getByRole("button", {
        name: "Start maintenance",
      });
      const end = management.getByRole("button", { name: "End maintenance" });
      await start.waitFor();
      const duration = management.getByLabel("Duration");
      assert.equal(await duration.inputValue(), "6h");
      await management.getByLabel("Reason").fill("Battery conservation <test>");
      await start.focus();
      await check("start");
      await start.press("Enter");
      await end.waitFor();
      await management.getByText(/Battery conservation <test>/).waitFor();
      assert.match(await management.innerText(), /On until/);
      await check("on");
      await page.selectOption("#station", "iphone6s-01");
      await start.waitFor();
      await duration.selectOption("indefinite");
      await start.click();
      await end.waitFor();
      await page.getByRole("link", { name: "Overview", exact: true }).click();
      await page.locator("#sites").getByText("Monitoring is paused").waitFor();
      assert.match(
        await page.locator("#nodes").innerText(),
        /Maintenance until manually disabled\s+Disconnected/,
      );
      await page.locator("#sites").scrollIntoViewIfNeeded();
      await check("paused");
      for (const id of ["duo-s-01", "iphone6s-01"]) {
        await page.locator("#nodes").getByText(id, { exact: true }).click();
        await end.click();
        await start.waitFor();
        await page.getByRole("link", { name: "Overview", exact: true }).click();
      }
      await page
        .locator("#sites")
        .getByText("Slope Anomaly Index unavailable")
        .waitFor();
      assert.equal(await page.locator("#sites dl").count(), 0);
      await page.locator("#sites").scrollIntoViewIfNeeded();
      await check("unavailable");
      // Pin a partial snapshot so desktop and mobile see the same live values
      // despite fixture aging during the browser matrix.
      await page.route("**/api/v1/sites", (route) =>
        route.fulfill({
          json: {
            sites: [
              {
                name: "Experimental slope",
                id: "lab",
                nodes: [{ id: "duo-s-01" }, { id: "iphone6s-01" }],
              },
            ],
            summaries: {
              lab: {
                state: "degraded",
                reporting: 1,
                eligible: 2,
                maintenance: 0,
                missing_environment: true,
                disconnected: 1,
              },
            },
            assessments: {
              "duo-s-01": {
                eligible: true,
                connectivity: "Disconnected",
                movement: { state: "stale" },
              },
              "iphone6s-01": {
                eligible: true,
                contributing: true,
                connectivity: "Reporting",
                movement: { state: "available", inclination_deg: 0.18 },
              },
            },
          },
        }),
      );
      await page.evaluate(() =>
        document.dispatchEvent(new Event("visibilitychange")),
      );
      await page
        .locator("#sites")
        .getByText("Environmental measurements are unavailable")
        .waitFor();
      const partial = await page.locator("#sites").innerText();
      assert.match(partial, /Environmental measurements are unavailable/);
      assert.match(partial, /iphone6s-01/);
      assert.match(partial, /0\.18°/);
      assert.doesNotMatch(partial, /stale/i);
      await page.locator("#sites").scrollIntoViewIfNeeded();
      await check("partial");
      assert.deepEqual(errors, []);
      await page.close();
      console.log(width, colorScheme, "maintenance passed");
    }
} finally {
  await browser.close();
}
