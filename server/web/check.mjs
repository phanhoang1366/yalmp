import { chromium } from "playwright-core";
import { strict as assert } from "node:assert";
import { join } from "node:path";
import { tmpdir } from "node:os";
const browser = await chromium.launch({ channel: "chrome", headless: true });
try {
  for (const width of [1200, 375]) {
    const page = await browser.newPage({
      viewport: { width, height: width === 375 ? 667 : 800 },
      colorScheme: width === 375 ? "dark" : "light",
    });
    const errors = [];
    page.on("pageerror", (e) => errors.push(e));
    let mode = "loading";
    let resume;
    const pending = new Promise((resolve) => (resume = resolve));
    await page.route("**/api/v1/nodes", async (route) => {
      if (mode === "loading") await pending;
      if (mode === "error") return route.abort();
      if (mode === "empty") return route.fulfill({ json: [] });
      return route.continue();
    });
    await page.goto(process.env.SW_URL || "http://127.0.0.1:18081/");
    await page.getByText("Loading readings…").waitFor();
    mode = "normal";
    resume();
    await page.getByText("Disconnected", { exact: true }).first().waitFor();
    await page.getByText("Stale", { exact: true }).first().waitFor();
    async function check(view) {
      assert(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
        view,
      );
      await page.screenshot({
        path: join(tmpdir(), "slope-" + width + "-" + view + ".png"),
      });
    }
    await check("overview");
    await page.getByRole("link", { name: "demo", exact: true }).first().click();
    await page.locator("svg").waitFor();
    await check("detail");
    await page.locator("svg").scrollIntoViewIfNeeded();
    await check("plot");
    await page.getByRole("link", { name: "System", exact: true }).click();
    await page.getByText("Write failures").waitFor();
    await check("system");
    await page.getByRole("link", { name: "Overview", exact: true }).click();
    mode = "error";
    await page.getByText(/Server unavailable/).waitFor();
    assert(
      await page
        .locator("#nodes")
        .innerText()
        .then((s) => s.includes("duo-s-01")),
    );
    mode = "empty";
    await page.getByText("No nodes have reported.").waitFor();
    assert.deepEqual(errors, []);
    console.log(width, "passed", tmpdir());
    await page.close();
  }
} finally {
  await browser.close();
}
