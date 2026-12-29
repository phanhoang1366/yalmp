import { chromium } from "playwright-core";
import { strict as assert } from "node:assert";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { fileURLToPath } from "node:url";
import {
  scenario,
  trace,
  partial,
  awaiting,
  offlinePhone,
  recovering,
  delivery,
} from "./warning-fixtures.mjs";

// Serve only built assets and synthetic responses. No external connections.
const origin = "https://slopewatch.example.test";
const browser = await chromium.launch({ channel: "chrome", headless: true });
try {
  for (const width of [1366, 768, 375])
    for (const colorScheme of ["light", "dark"]) {
      const page = await browser.newPage({
        viewport: { width, height: width === 375 ? 667 : 900 },
        colorScheme,
        hasTouch: width === 375,
        timezoneId: "America/New_York",
        reducedMotion: "reduce",
      });
      page.setDefaultTimeout(7000);
      const errors = [];
      page.on("pageerror", (e) => {
        console.error(e);
        errors.push(e);
      });
      const { sites, warnings, east, history, candidate } = scenario();
      warnings.notification_mode = "disabled";
      history.events[0].notification = {
        id: 11,
        status: "delivered",
        attempts: 1,
        delivered: warnings.now - 110000,
      };
      let failure = false,
        block,
        release;
      const system = {
        delivery: delivery(warnings.now),
        now: warnings.now - 3000,
        sites_configured: true,
        uptime_s: 12,
        mqtt: true,
        messages_per_second: 2,
        database_bytes: 1024,
        maps: {},
        mqtt_session_present: true,
        mqtt_backpressure: 0,
      };
      const resetRequests = [];
      let pending = 0,
        overlap = false,
        gate;
      await page.route("**/*", async (route) => {
        const u = new URL(route.request().url());
        if (u.origin !== origin) return route.abort();
        if (
          u.pathname === "/" ||
          /^\/assets\/[a-zA-Z0-9_.-]+$/.test(u.pathname)
        )
          return route.fulfill({
            path: fileURLToPath(
              new URL(
                "dist" + (u.pathname === "/" ? "/index.html" : u.pathname),
                import.meta.url,
              ),
            ),
          });
        const q = u.searchParams;
        let json = [];
        switch (u.pathname.slice("/api/v1/".length)) {
          case "warnings/east/reset": {
            const request = route.request();
            resetRequests.push([
              request.method(),
              request.headers()["x-slopewatch-action"],
              request.postDataJSON(),
            ]);
            if (resetRequests.length === 1)
              return route.fulfill({ status: 409 });
            history.events.unshift({
              id: 10,
              at: warnings.now,
              site: "east",
              policy_digest: "current",
              detail: {
                state: "UNASSESSED",
                previous_state: "WARNING",
                reset: {
                  actor: "operator",
                  reason: request.postDataJSON().reason,
                  previous_transition_id: 9,
                },
              },
            });
            Object.assign(east, {
              state: "UNASSESSED",
              last_rule: "administrative_reset",
              last_transition_id: 10,
              entered_at: warnings.now,
            });
            warnings.reset_tokens = {};
            json = { id: 10, site: "east", state: "UNASSESSED" };
            break;
          }
          case "warnings":
            if (++pending > 1) overlap = true;
            if (gate) await gate;
            pending--;
            if (failure) return route.fulfill({ status: 503 });
            json = warnings;
            break;
          case "sites":
            json = sites;
            break;
          case "system":
            json = system;
            break;
          case "notifications":
            json = {
              mode: "enabled",
              configured: true,
              external: true,
              days: 30,
              can_test: false,
              counts: { delivered: 1, retrying: 1 },
              last_accepted: warnings.now - 110000,
              last_failed: warnings.now,
              last_error: "Discord rate limit",
              recent: [
                {
                  id: 12,
                  site: "east",
                  title: "WARNING escalation",
                  created: warnings.now,
                  status: "retrying",
                  attempts: 1,
                  error: "Discord rate limit",
                  preview:
                    "Observed contribution 42 points\nEvidence · degraded · 70% weight",
                },
              ],
            };
            break;
          case "warnings/history":
            json =
              q.get("site") === "east" &&
              warnings.sites.east === east &&
              !q.has("before")
                ? history
                : { site: q.get("site"), events: [], policies: {} };
            break;
          case "warnings/timeline":
            if (block && q.get("site") === "east") await block;
            json = trace(q);
            if (warnings.sites.east !== east) {
              json.transitions = [];
              json.samples = json.samples
                .slice(-72)
                .map(([at], i) => [
                  at,
                  i < 48 ? null : 4.57,
                  4.57,
                  i < 48 ? 0.7 : 1,
                  "insufficient",
                  "available",
                  1,
                ]);
            }
            break;
        }
        return route.fulfill({ json });
      });
      const text = async (id) => page.locator(id).innerText();
      const wait = async (id, str) =>
        page.locator(id).getByText(str).first().waitFor();
      const refresh = async () => {
        const done = page.waitForResponse(
          (r) => r.url() === origin + "/api/v1/warnings",
        );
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
      const check = async (label) => {
        assert.deepEqual(errors, []);
        assert.deepEqual(
          await page.evaluate(() =>
            [
              ...document.querySelectorAll(
                "body,nav,#site,#site table,#sitePlot",
              ),
            ]
              .filter((e) => e.scrollWidth > e.clientWidth + 1)
              .map((e) => e.id || e.tagName),
          ),
          [],
          label,
        );
        await page.screenshot({
          path: join(tmpdir(), `c322-${width}-${colorScheme}-${label}.png`),
          fullPage: true,
        });
      };
      const init = awaiting(east);
      warnings.sites.east = init;
      sites.sites[0].nodes[1].id = "iphone6s-01";
      sites.assessments["iphone6s-01"] = sites.assessments["duo-s-01"];
      await page.goto(origin + "/#site/east");
      await wait("#decision", "4.6 / 100");
      await wait("#traceLegend", "No confirmed state");
      await wait("#transitions", "No confirmed transitions");
      await wait("#sync", "System check");
      // Surface configuration defects before a warning. Do not manufacture
      // an inventory link for a device that has never registered.
      assert.equal(await text("#sitePreflight"), "");
      sites.sites[0].nodes.push({ id: "typo-01", role: "stationary" });
      const missing = {
        connectivity: "Unknown",
        movement: { state: "no_readings" },
        preflight: {
          discovered: false,
          readiness: "undiscovered",
          baseline: "unknown",
          inputs: { T: "no_readings" },
          capabilities: null,
        },
      };
      sites.assessments["typo-01"] = missing;
      const originalSummary = init.summary;
      init.summary = { ...originalSummary, eligible: 3 };
      await refresh();
      await wait("#sitePreflight", "2 of 3 configured members discovered");
      assert.match(await text("#sitePreflight"), /typo-01 · Never registered/);
      assert.match(
        await text("#sitePreflight"),
        /Full maintenance and warning reset are unavailable/,
      );
      assert.equal(
        await page.locator("#members a[href='#node/typo-01']").count(),
        0,
      );
      await check("membership");
      sites.assessments["typo-01"] = {
        connectivity: "Disconnected",
        movement: { state: "stale" },
        preflight: {
          discovered: true,
          readiness: "unavailable",
          baseline: "required",
          inputs: { T: "disconnected" },
          capabilities: { accelerometer: true },
          last_received_at: sites.at - 7200000,
        },
      };
      await refresh();
      await wait("#sitePreflight", "typo-01 · Inclination baseline required");
      assert.doesNotMatch(await text("#sitePreflight"), /Never registered/);
      assert.match(
        await text("#members"),
        /Disconnected .*Last received 2 h ago/,
      );
      const reconnected = sites.assessments["typo-01"];
      reconnected.connectivity = "Reporting";
      reconnected.preflight.baseline = "available";
      reconnected.preflight.readiness = "ready";
      reconnected.preflight.inputs = { T: "good", D: "good", V: "good" };
      await refresh();
      await page
        .locator("#sitePreflight .membership")
        .waitFor({ state: "detached" });
      assert.match(
        await text("#members"),
        /Reporting · Assessment inputs ready · Baseline available/,
      );
      sites.sites[0].nodes.pop();
      delete sites.assessments["typo-01"];
      init.summary = originalSummary;
      await refresh();
      assert.match(await text("#sync"), /03:12:07/);
      assert.match(await text("#contributions"), /Evaluated 15:12:10/);
      const initial = await text("#decision");
      assert.match(initial, /Awaiting assessment/);
      assert.match(initial, /iphone6s-01 inclination is 0.60°.*less than 0.5°/);
      assert.match(initial, /All scoring inputs available/);
      assert.doesNotMatch(
        initial,
        /Entered|Reason for current state|Shadow mode|UNASSESSED|No active|Waiting for confirmation|0 in maintenance|insufficient/i,
      );
      assert.equal(
        await page
          .locator("#decision .nextStep,#decision .decisionTimes")
          .count(),
        0,
      );
      assert.match(await text("#contributions"), /85.1% observation coverage/);
      assert.match(await text("#contributions"), /0.00 pp\/min/);
      assert.doesNotMatch(await text("#contributions"), /-0.00|laboratory-v1/);
      assert.equal(
        await page
          .locator("#contributions a[href='#node/iphone6s-01']")
          .count(),
        2,
      );
      await check("awaiting");
      await page.locator("#decision [data-key=checks]>summary").click();
      assert.match(
        await text("#decision"),
        /duo-s-01.*78.1% observation coverage/,
      );
      assert.match(await text("#decision"), /Shadow mode/);
      await page.locator("#decision [data-key=checks]>summary").click();
      await page.locator("#contributions summary").click();
      assert.match(
        await text("#contributions"),
        /percentage points per minute/,
      );
      await page.locator("#contributions summary").click();
      await page.locator("nav a[href='#overview']").click();
      await wait("#sites", "Site conditions");
      assert.match(await text("#sites"), /iphone6s-01 inclination/);
      assert.doesNotMatch(
        await text("#sites"),
        /Assessment available|Shadow mode|UNASSESSED|0 in maintenance/,
      );
      await check("initial-overview");
      await page.locator("#sites a[href='#site/east']").first().click();
      await wait("#decision", "4.6 / 100");
      init.blocked = ["missing_T:baseline_required"];
      init.clearance_blocks = [];
      await refresh();
      await wait("#decision", "An inclination baseline is required");
      init.blocked = ["new_check:<untrusted>"];
      await refresh();
      await wait("#decision", "Unrecognized assessment check");
      assert.equal(await page.locator("#decision untrusted").count(), 0);
      init.blocked = [];
      init.reasons = [];
      await refresh();
      await wait("#decision", "No confirmation reason reported");
      init.quality = "degraded";
      init.movement[0].inclination_deg = 0.2;
      init.assessment.features.D.value = -0.0002;
      init.assessment.features.T.value = 0.2;
      init.candidates = [
        {
          ...candidate,
          rule: "initial_normal",
          target: "NORMAL",
          required_ms: 30000,
          eligible_ms: 18000,
        },
      ];
      await refresh();
      await wait("#decision", "18 of 30 seconds confirmed");
      assert.doesNotMatch(await text("#contributions"), /-0.00/);
      assert.equal(
        await page.locator("#decision progress").getAttribute("value"),
        "18000",
      );
      init.candidates = [];
      init.blocked = ["movement_incomplete:duo-s-01/T"];
      init.last_interruption = {
        rule: "initial_normal",
        reason: "condition_cleared",
        at: warnings.evaluated_at - 1000,
        blocked: init.blocked,
      };
      await refresh();
      await wait("#decision", "78.1% observation coverage");
      assert.equal(await page.locator("#decision progress").count(), 0);
      await page.locator("#decision [data-key=checks]>summary").click();
      await wait("#decision", "Last interruption");
      await page.locator("#decision [data-key=checks]>summary").click();
      const duoT = offlinePhone(init);
      await refresh();
      await wait("#contributions", "70.7% observation coverage");
      assert.match(await text("#contributions"), /80% required/);
      assert.match(
        await text("#contributions"),
        /Requires current inclination/,
      );
      assert.match(
        await text("#contributions"),
        /iphone6s-01 · Excluded for maintenance/,
      );
      await page.locator("#members [data-key=member-duo-s-01]>summary").click();
      assert.match(
        await text("#members"),
        /3.533 s observed.*1.467 s before evaluation/,
      );
      Object.assign(duoT, {
        samples: 5,
        coverage: 0.9048,
        eligible_ms: 4524,
        short_receipt_span: true,
        at: warnings.evaluated_at - 474,
      });
      await refresh();
      await wait("#contributions", "Readings arrived too close together");
      await check("coverage");
      const retained = recovering(east);
      warnings.sites.east = retained;
      sites.sites[0].nodes.push({ id: "typo-01", role: "stationary" });
      sites.assessments["typo-01"] = missing;
      retained.clearance_blocks = [
        ...(retained.clearance_blocks ?? []),
        "movement_incomplete:typo-01/T",
      ];
      await refresh();
      await wait(
        "#sitePreflight",
        "Missing movement evidence blocks warning recovery.",
      );
      retained.clearance_blocks.pop();
      sites.sites[0].nodes.pop();
      delete sites.assessments["typo-01"];
      sites.summaries.east.maintenance = 1;
      await refresh();
      await wait(
        "#sitePreflight",
        "Reset unavailable. Put every configured member in maintenance before resetting.",
      );
      sites.summaries.east.maintenance = 0;
      await refresh();
      await wait(".decisionGrid", "Recovery blocked");
      assert.match(
        await text(".decisionGrid"),
        /duo-s-01 relative inclination is 1.13°.*WATCH requires less than 0.8°/,
      );
      assert.doesNotMatch(
        await text(".decisionGrid"),
        /Recovery conditions held|meets the watch/,
      );
      assert.match(await text(".decisionTimes"), /Reason at entry/);
      assert.equal(await page.locator("#decision progress").count(), 0);
      await check("retained");
      retained.supported = true;
      retained.support_rule = "score_warning";
      await refresh();
      await wait(".decisionGrid", "support WARNING");
      assert.doesNotMatch(
        await text(".decisionGrid"),
        /Retained|meets the watch/,
      );
      retained.supported = false;
      delete retained.support_rule;
      retained.recovery.blockers.unshift({
        code: "original_source_missing",
        node: "iphone6s-01",
        channel: "T",
        quality: "disconnected",
      });
      await refresh();
      await wait(".decisionGrid", "Original source iphone6s-01");
      assert.match(
        await text(".decisionGrid"),
        /Disconnected.*Current inclination from duo-s-01/,
      );
      retained.recovery = {
        ...retained.recovery,
        status: "pending",
        eligible_ms: 84000,
        blockers: [],
      };
      retained.candidates = [
        {
          ...candidate,
          rule: "recovery_confirmed",
          target: "WATCH",
          required_ms: 180000,
          eligible_ms: 84000,
        },
      ];
      await refresh();
      await wait(".decisionGrid", "84 / 180 s eligible");
      assert.doesNotMatch(
        await text(".decisionGrid"),
        /blocked|meets the watch/,
      );
      await check("recovering");
      warnings.sites.east = east;
      const soilEvidence = east.assessment.features.S;
      Object.assign(soilEvidence.calibration, { dry_adc: 3260, wet_adc: 1270 });
      soilEvidence.calibration_range = {
        input_adc: 1189,
        status: "beyond_wet_reference",
        clamped: true,
      };
      soilEvidence.components.level.value = 100;
      sites.sites[0].nodes[1].id = "probe-01";
      await page.reload();
      await wait("#decision", "64.5 / 100");
      await page.locator("#sitePlot .Observed").waitFor({ state: "attached" });
      await page.locator("#transitions summary").first().waitFor();
      assert.match(await text("#decision"), /12 \/ 15 s eligible/);
      assert.match(await text("#contributions"), /26.25 \/ 35/);
      assert.match(await text("#contributions"), /3\.20 pp\/min/);
      assert.match(await text("#contributions"), /Provisional calibration/);
      assert.match(
        await text("#contributions"),
        /Beyond wet reference.*ADC changes/,
      );
      assert.match(await text("#traceLegend"), /Asia\/(Ho_Chi_Minh|Saigon)/);
      assert(
        (await page.locator("#sitePlot .SAI").getAttribute("d")).split("M")
          .length >= 4,
        "gap bridged",
      );
      await check("complete");
      const contrast = await page.evaluate(() => {
        const lum = (rgb) =>
          rgb
            .match(/\d+/g)
            .map(Number)
            .slice(0, 3)
            .map((n) => n / 255)
            .reduce(
              (sum, n, i) =>
                sum +
                [0.2126, 0.7152, 0.0722][i] *
                  (n <= 0.04045 ? n / 12.92 : ((n + 0.055) / 1.055) ** 2.4),
              0,
            );
        const bg = lum(
          getComputedStyle(document.documentElement).backgroundColor,
        );
        return ["UNASSESSED", "NORMAL", "WATCH", "WARNING", "CRITICAL"].map(
          (name) => {
            const sample = document.createElement("span");
            sample.className = name;
            document.body.append(sample);
            const fg = lum(getComputedStyle(sample).color);
            sample.remove();
            return (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
          },
        );
      });
      assert(
        contrast.every((c) => c >= 4.5),
        contrast.join(", "),
      );
      await page.locator("#sitePlot").press("ArrowRight");
      assert.match(await text("#siteInspect"), /SAI/);
      if (width === 375) await page.locator("#sitePlot").tap();
      else await page.locator("#sitePlot").hover();
      assert.match(await text("#siteInspect"), /scoring inputs by weight/);
      assert.doesNotMatch(
        await text("#siteInspect"),
        /Observation quality unavailable/,
      );
      await page.locator("#decision .entry").press("Enter");
      const detail = await text("#transitions");
      assert.match(detail, /Notification #11 · Accepted by Discord/);
      assert.match(detail, /old-warning v2/);
      assert.match(detail, /old-scoring v3/);
      assert.match(detail, /threshold 1.7°/);
      await page.locator("#decision [data-key=checks]>summary").click();
      candidate.eligible_ms = 13000;
      await refresh();
      await wait("#decision", "13 / 15 s eligible");
      partial(east);
      await refresh();
      await wait("#decision", "33.0 points");
      assert.match(await text("#decision"), /33.0–63.0/);
      assert.match(
        await text("#decision"),
        /70% of scoring inputs available by weight/,
      );
      assert.doesNotMatch(await text("#decision"), /47.1|33.0 \/ 100/);
      assert.equal(
        await page.locator("#decision progress").getAttribute("value"),
        "8000",
      );
      assert.equal(
        await page.locator("#decision [data-key=checks][open]").count(),
        1,
      );
      assert.equal(await page.locator("#transitions>details[open]").count(), 1);
      await check("partial");
      await page.locator("#older").click();
      await wait("#transitions", "No confirmed transitions");
      await page.locator("#newer").click();
      await page.locator("#transitions summary").first().waitFor();
      if (width === 1366 && colorScheme === "light") {
        let resume;
        gate = new Promise((resolve) => (resume = resolve));
        const waiting = page.waitForRequest(
          (r) => r.url() === origin + "/api/v1/warnings",
        );
        await page.evaluate(() =>
          document.dispatchEvent(new Event("visibilitychange")),
        );
        await waiting;
        await page.evaluate(() =>
          document.dispatchEvent(new Event("visibilitychange")),
        );
        await wait("#decision", "Progress unavailable");
        assert.equal(await page.locator("#decision progress").count(), 0);
        resume();
        gate = null;
        await wait("#decision", "8 / 10 s eligible");
        warnings.evaluated_at -= 1000;
        east.state = "NORMAL";
        await refresh();
        await wait("#decision", "Evaluation is outdated");
        assert.match(await text("#decision"), /WATCH · Retained/);
        assert.equal(await page.locator("#decision progress").count(), 0);
        warnings.evaluated_at += 1000;
        east.state = "NORMAL";
        east.quality = "good";
        east.candidates = [
          {
            ...candidate,
            rule: "score_watch",
            target: "WATCH",
            required_ms: 30000,
          },
        ];
        await refresh();
        await wait("#decision", "WATCH candidate");
        assert.match(await text("#decision"), /NORMAL/);
        east.candidates = [];
        east.resets = [{ rule: "score_watch", reason: "observation_gap" }];
        await refresh();
        await wait("#decision", "Interrupted");
        assert.equal(await page.locator("#decision progress").count(), 0);
        east.resets = [];
        east.candidates = [
          {
            ...candidate,
            rule: "inclination_critical",
            node: "duo-s-01",
            target: "CRITICAL",
            eligible_ms: 3000,
            required_ms: 10000,
          },
        ];
        // Actual observed points can be far below the score gate on a
        // movement override. The browser must not veto a backend candidate.
        east.assessment.observed_contribution = 35;
        east.assessment.lower_bound = 35;
        east.assessment.upper_bound = 65;
        Object.assign(east.assessment.features.T, {
          score: 100,
          value: 5.1,
          contribution: 35,
        });
        for (const k of ["D", "V"])
          Object.assign(east.assessment.features[k], {
            score: 0,
            value: 0,
            contribution: 0,
          });
        east.movement[0].inclination_deg = 5.1;
        await refresh();
        await wait("#decision", "Movement override · 5.10°");
        east.state = "CRITICAL";
        east.candidates = [
          {
            ...candidate,
            rule: "recovery_confirmed",
            target: "WARNING",
            eligible_ms: 84000,
            required_ms: 120000,
          },
        ];
        east.blocked = [];
        await refresh();
        await wait("#decision", "Recovery to WARNING");
        east.candidates = [];
        east.blocked = ["displacement_persists:duo-s-01"];
        east.active_overrides = [];
        east.supported = false;
        await refresh();
        await wait("#decision", "Recovery blocked");
        east.assessment.disagreements = [
          {
            feature: "T",
            comparison_group: "mount",
            low_node: "duo-s-01",
            high_node: "probe-01",
            points: 28,
          },
        ];
        await refresh();
        await wait("#members", "differ by 28.0");
        east.assessment.disagreements = [];
        east.assessment.reasons = ["T:delayed", "unexpected_reason"];
        east.summary.state = "available";
        east.summary.missing_environment = false;
        await refresh();
        await wait("#decision", "Delayed observations excluded");
        east.summary.state = "paused";
        east.summary.eligible = 0;
        east.summary.maintenance = 2;
        east.quality = "paused";
        await refresh();
        await wait("#decision", "Monitoring is paused");
        warnings.error = "persistence_failed";
        await refresh();
        await wait("#decision", "Decision could not be saved");
        warnings.error = "";
      }
      east.state = "WARNING";
      east.last_support_at = warnings.evaluated_at - 70000;
      east.blocked = ["missing_T:stale"];
      east.supported = false;
      east.quality = "unavailable";
      east.assessment.available_weight = 0;
      east.assessment.status = "unavailable";
      east.candidates = [];
      east.summary.state = "unavailable";
      await refresh();
      await wait("#decision", "WARNING · Retained");
      await wait("#decision", "Slope Anomaly Index unavailable");
      await wait("#decision", "Last supporting observation");
      assert.match(await text("#decision"), /11:00/);
      failure = true;
      await refresh();
      await wait("#decision", "Progress unavailable");
      assert.match(await text("#decision"), /WARNING · Retained/);
      assert.doesNotMatch(await text("#decision"), /NORMAL/);
      failure = false;
      await refresh();
      assert(await page.locator("#resetWarning").isHidden());
      east.quality = east.summary.state = "paused";
      east.summary.maintenance = 2;
      east.summary.eligible = 0;
      await refresh();
      assert(await page.locator("#resetWarning").isHidden());
      warnings.reset_tokens = { east: "previous" };
      await refresh();
      await page.locator("#resetWarning summary").click();
      await page.fill("#resetReason", "Old draft");
      await page.check("#resetConfirm");
      warnings.reset_tokens.east = "latest";
      await refresh();
      assert.equal(await page.inputValue("#resetReason"), "");
      assert(!(await page.isChecked("#resetConfirm")));
      await page.locator("#resetWarning summary").click();
      const why = "Replaced <mount> & checked alignment";
      await page.fill("#resetReason", why);
      const save = page.getByRole("button", { name: "Confirm reset" });
      await save.click();
      assert.equal(resetRequests.length, 0);
      await page.check("#resetConfirm");
      await refresh();
      assert.equal(await page.inputValue("#resetReason"), why);
      await check("reset");
      await save.click();
      await wait("#resetStatus", "Warning or maintenance changed");
      assert(!(await page.isChecked("#resetConfirm")));
      assert.deepEqual(resetRequests, [
        [
          "POST",
          "warning-reset",
          { token: "latest", confirm: true, reason: why },
        ],
      ]);
      await page.check("#resetConfirm");
      await save.click();
      await wait("#decision", "Administrative reset");
      assert(await page.locator("#resetWarning").isHidden());
      await wait("#transitions", "Administrative reset");
      await page.locator("#decision .entry").click();
      await wait("#transitions", why);
      assert.equal(await page.locator("#transitions mount").count(), 0);
      assert.equal(resetRequests.length, 2);
      Object.assign(east, {
        state: "WARNING",
        last_rule: "inclination_warning",
        last_transition_id: 9,
        quality: "unavailable",
      });
      east.summary.state = "unavailable";
      delete warnings.reset_tokens;
      await refresh();
      block = new Promise((resolve) => (release = resolve));
      await page.selectOption("#siteRange", "1440");
      await page.selectOption("#siteChoice", "west");
      release();
      block = undefined;
      await wait("#decision", "Awaiting assessment");
      await wait("#plotMessage", "No assessment samples");
      assert.doesNotMatch(await text("#site"), /duo-s-01|old-warning|64.5/);
      await page.reload();
      await wait("#decision", "Awaiting assessment");
      assert.equal(await page.inputValue("#siteChoice"), "west");
      assert.equal(await page.inputValue("#siteRange"), "1440");
      await page.locator("nav a[href='#overview']").click();
      await wait("#sites", "WARNING · Retained");
      assert.doesNotMatch(await text("#sites"), /3\.00°/);
      await check("overview");
      warnings.sites.east = recovering(scenario().east);
      await refresh();
      await wait("#sites", "Recovery blocked by relative inclination");
      assert.doesNotMatch(await text("#sites"), /requires less than|0\.8°/);
      warnings.mode = "experimental";
      warnings.notification_mode = "enabled";
      sites.sites[0].nodes.push({ id: "typo-01", role: "stationary" });
      sites.assessments["typo-01"] = missing;
      await page.locator("nav a[href='#system']").click();
      await wait("#engine", "Experimental mode");
      await wait("#engine", "Check typo-01");
      assert.equal(
        await page.locator("#engine a[href='#site/east']").count(),
        1,
      );
      sites.sites[0].nodes.pop();
      delete sites.assessments["typo-01"];
      await wait("#notifications", "Discord notifications are enabled");
      assert(await page.locator("#testNotification").isHidden());
      await page.locator("#notifications summary").first().click();
      await wait("#notifications", "Retry pending");
      await page.locator("#notifications summary").last().click();
      await wait("#notifications", "Observed contribution");
      await page.locator("#notifications").scrollIntoViewIfNeeded();
      await check("notifications");
      await wait("#delivery", "-120 ms");
      assert.match(await text("#delivery"), /3 \/ 300/);
      assert.match(await text("#delivery"), /1.42 s/);
      assert.match(await text("#delivery"), /—/);
      await page.locator("#delivery summary").click();
      await wait("#delivery", "Apparent delivery delay");
      await wait("#delivery", "-180 ms");
      await check("delivery");
      if (width === 375 && colorScheme === "dark") {
        system.delivery.streams = [];
        system.delivery.from = system.delivery.at - 2000;
        await page.reload();
        await wait("#delivery", "No motion or environmental observations");
        await wait("#delivery", "Since collector restart");
        sites.sites = [];
        warnings.sites = {};
        await page.goto(origin + "/#site/missing");
        await page.reload();
        await wait("#siteNotice", "No sites configured");
      }
      assert.deepEqual(errors, []);
      assert(!overlap);
      await page.close();
      console.log(width, colorScheme, "passed");
    }
} finally {
  await browser.close();
}
