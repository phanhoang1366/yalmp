// Exercise a real browser at a repository subpath. No network or hardware.
import { chromium } from "playwright-core";
import { join } from "node:path";
import assert from "node:assert/strict";

const root = process.argv[2];
if (!root) throw Error("Pass the assembled Pages directory.");
const browser = await chromium.launch({ channel: "chrome", headless: true });
try {
  const page = await browser.newPage({
    viewport: { width: 1100, height: 820 },
  });
  page.setDefaultTimeout(12000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => {
    if (m.type() === "error" || m.text().includes("SYNTHETIC"))
      errors.push(m.text());
  });
  await page.route("**/*", (route) => {
    const req = route.request(),
      url = new URL(req.url());
    if (
      url.origin !== "https://example.invalid" ||
      !url.pathname.startsWith("/yalmp/") ||
      req.method() !== "GET" ||
      url.search ||
      url.href.includes("SYNTHETIC")
    ) {
      errors.push("unexpected browser request");
      return route.abort();
    }
    return route.fulfill({
      path: join(root, url.pathname.slice(7) || "index.html"),
    });
  });
  await page.addInitScript(() => {
    let controller;
    window.serialEvents = [];
    const port = {
      async open() {
        window.closedPort = false;
        window.serialEvents.push("open");
        this.readable = new ReadableStream({
          start(c) {
            controller = c;
          },
        });
        this.writable = new WritableStream({
          write(bytes) {
            const { op, id, config, stage } = JSON.parse(
              new TextDecoder().decode(bytes).slice(4),
            );
            window.serialEvents.push(op);
            const data = {
              hello: {
                chip: "ESP32-S3",
                node_id: "test",
                firmware: "test",
                flash: 16777216,
                psram: 8388608,
                device_id: "abcdef",
              },
              status: {
                values: {
                  temperature_c: null,
                  humidity_percent: null,
                  rain_raw: 0,
                },
                rain_mv: 0,
                ...window.adcBatch,
                age_ms: 100,
                env_s: 5,
                provisioning: true,
                free_heap_bytes: 123456,
              },
              get_config: {
                node_id: "test",
                host: "test.invalid",
                ssid: "example",
                prefix: "slopewatch/v1/nodes",
                port: 8883,
                username: "test",
                env_s: 5,
                health_s: 10,
                capacity: 32,
                max_age_s: 300,
                dht: true,
                rain: true,
                soil: false,
                dht_pin: 4,
                rain_pin: 5,
                soil_pin: 6,
              },
            }[op];
            if (op === "set_config") {
              window.valid =
                config.ssid === "example" &&
                config.mqtt_password === "SYNTHETIC" &&
                config.dht &&
                !config.soil &&
                config.rain_pin === 5;
              window.stage = id;
            }
            if (op === "save")
              window.saved = window.valid && stage === window.stage;
            controller.enqueue(
              new TextEncoder().encode(
                "SW1<" + JSON.stringify({ id, v: 1, ok: true, data }) + "\n",
              ),
            );
          },
        });
      },
      async setSignals(signals) {
        window.serialEvents.push(signals);
        if (window.failSignals) throw Error("Unsupported");
      },
      async close() {
        window.serialEvents.push("close");
        window.closedPort = !this.readable.locked && !this.writable.locked;
      },
    };
    Object.defineProperty(navigator, "serial", {
      value: { requestPort: async () => port, addEventListener() {} },
    });
  });
  await page.goto("https://example.invalid/yalmp/");
  await page.waitForFunction(() =>
    document.querySelector("#release").textContent.includes("Available"),
  );
  if (process.env.SCREENSHOTS)
    await page.screenshot({ path: join(root, "..", "disconnected.png") });
  await page.click("#connect");
  await page.waitForSelector("#settings:not([hidden])").catch(async (e) => {
    console.error(await page.innerText("body"), errors);
    throw e;
  });
  const readings = await page.innerText("#readings");
  for (const value of ["Invalid", "0 · 0 mV", "Disabled"])
    assert(readings.includes(value));
  assert(await page.isHidden("#adc")); // Older firmware without batch statistics.
  await page.evaluate(() => {
    window.adcBatch = {
      values: { rain_raw: 4095, soil_raw: 2469 },
      rain_mv: null,
      rain_adc: { min: 4095, median: 4095, max: 4095, spread: 0 },
      soil_adc: { min: 2458, median: 2469, max: 2476, spread: 18 },
    };
  });
  await page.waitForSelector("#adc");
  assert.deepEqual(await page.locator("#adc tbody tr").allInnerTexts(), [
    "Rain\t4095\t4095\t4095\t0",
    "Soil\t2458\t2469\t2476\t18",
  ]);
  if (process.env.SCREENSHOTS)
    await page.screenshot({
      path: join(root, "..", "connected.png"),
      fullPage: true,
    });
  await page.evaluate(() => {
    window.adcBatch.values.soil_raw = null;
    delete window.adcBatch.soil_adc;
  });
  await page.waitForFunction(
    () => document.querySelectorAll("#adc tbody tr").length === 1,
  );
  assert(!(await page.innerText("#adc")).includes("Soil"));
  // Disconnect a reporting board without saving, rebooting or flashing.
  await page.click("#connect");
  await page.waitForFunction(() => window.closedPort);
  assert.equal(await page.innerText("#message"), "USB serial port closed.");
  const events = await page.evaluate(() => window.serialEvents);
  const idle = { dataTerminalReady: false, requestToSend: false };
  assert.deepEqual(events.slice(0, 3), ["open", idle, "hello"]);
  assert(
    events.slice(3, -2).every((op) => ["status", "get_config"].includes(op)),
  );
  assert.deepEqual(events.slice(-2), [idle, "close"]);
  await page.click("#connect");
  await page.waitForSelector("#settings:not([hidden])");
  await page.fill("[name=wifi_password]", "SYNTHETIC");
  await page.fill("[name=mqtt_password]", "SYNTHETIC");
  await page.click("#settings .primary");
  await page.waitForFunction(() => window.saved);
  await page.waitForFunction(
    () => !document.querySelector("#connect").disabled,
  );
  assert(!(await page.innerText("#monitor")).includes("SYNTHETIC"));
  assert(
    await page.evaluate(() => !localStorage.length && !sessionStorage.length),
  );
  await page.emulateMedia({ colorScheme: "dark" });
  await page.setViewportSize({ width: 375, height: 780 });
  assert(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  );
  await page.evaluate(() => {
    window.failSignals = true;
  });
  await page.click("#connect");
  await page.waitForFunction(() => window.closedPort);
  assert.match(await page.innerText("#message"), /DTR and RTS/);
  assert.deepEqual(errors, []);
  console.log("Chrome commissioning check passed");
} finally {
  await browser.close();
}
