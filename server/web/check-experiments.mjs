import { strict as assert } from "node:assert";

// Runs inside check-maintenance's isolated, authenticated loopback preview.
export async function checkExperiments(
  page,
  origin,
  check,
  deferCatalog = false,
) {
  const click = async (name) =>
    page.getByRole("button", { name, exact: true }).click();
  const wait = async (selector, text) =>
    page.locator(selector).getByText(text).first().waitFor();
  const templates = page.locator(
    '#expStart[data-ready="1"] select[name=template]:enabled',
  );
  const waitForForm = async () => {
    const problem = page.locator("#expProblem").filter({ hasText: /\S/ });
    const blocked = page.locator("#expIntro").filter({
      hasText: /Read only|No monitoring sites|Open running experiment/,
    });
    try {
      await templates.or(problem).or(blocked).first().waitFor();
    } catch (cause) {
      throw new Error("Timed out waiting for the experiment template form", {
        cause,
      });
    }
    if (!(await templates.isVisible())) {
      const reason = await problem.or(blocked).first().innerText();
      assert.fail("Experiment template form unavailable · " + reason);
    }
  };
  const start = async (template) => {
    await waitForForm();
    await templates.selectOption(template);
    if (template === "EXP-02") {
      await page.fill("#expStart input[name=length_mm]", "300");
      await page.selectOption(
        "#expStart select[name=length_source]",
        "measured",
      );
    }
    await page.locator("#expStart input[name=name]").fill("<img src=x> board");
    await click("Start experiment");
    await wait("#expIntro", "<img src=x> board");
    assert.equal(await page.locator("#expIntro img").count(), 0);
  };
  // Exercise live readings arriving first in one variant. The others use
  // the ordinary network order. Release even when a live check fails.
  let release;
  const gate = new Promise((resolve) => {
    release = resolve;
  });
  const holdTemplates = async (route) => {
    await gate;
    await route.fallback();
  };
  const catalog = "**/api/v1/experiments/templates";
  if (deferCatalog) await page.route(catalog, holdTemplates);
  try {
    await page.goto(origin + "/#experiments");
    await wait("#expLive", "duo-s-01");
    await wait("#expLive", "iphone6s-01");
    await wait("#expLive", "Stale");
  } finally {
    release();
    if (deferCatalog) await page.unroute(catalog, holdTemplates);
  }
  await waitForForm();
  assert.deepEqual(
    (
      await templates
        .locator("option")
        .evaluateAll((options) => options.map((o) => o.value))
    ).sort(),
    [
      "CUSTOM",
      "EXP-01",
      "EXP-02",
      "EXP-03",
      "EXP-04",
      "EXP-05A",
      "EXP-05B",
      "EXP-06",
      "EXP-07",
    ],
    "Experiment catalog must offer all nine templates",
  );
  await check("new-run");
  await page.getByRole("link", { name: "Synthetic repeated arrivals" }).click();
  await wait("#expResults", "Usable delivered after restore");
  const outage = page
    .locator("#expResults table")
    .filter({ hasText: "Usable delivered after restore" });
  const cells = await outage
    .locator("tbody tr")
    .filter({ hasText: "duo-s-01 · MOT" })
    .locator("td")
    .allTextContents();
  assert.deepEqual(cells.slice(2), ["3", "3", "0", "3", "0", "0"]);
  await page.locator("#expBack").click();
  await page.getByRole("link", { name: "Synthetic plate response" }).click();
  await wait("#expResults", "Already wet");
  await wait("#expResults", "24.999");
  await wait("#expResults", "42 valid rain plate readings");
  const primary = page.locator("#expResults table").first();
  assert.equal(await primary.locator("tbody tr").count(), 6);
  assert.doesNotMatch(await primary.innerText(), /Angle|Bias|RMSE|SAI|wet = 1/);
  const link = await page
    .locator("#expResults a[download]")
    .last()
    .getAttribute("href");
  assert.match(link, /cutoff=.*dataset=.*timezone=/);
  const markdown = await page.evaluate(
    async (url) => (await fetch(url)).text(),
    link,
  );
  const zone = await page.evaluate(
    () => Intl.DateTimeFormat().resolvedOptions().timeZone,
  );
  assert(markdown.includes(zone));
  assert.match(markdown, /\+07:00/);
  assert((await page.locator("#expResults").innerText()).includes(zone));
  assert.match(markdown, /Action only/);
  await click("Drying or reset");
  await wait("#resultPlot output", "Drying or reset");
  await page.locator("#resultPlot").scrollIntoViewIfNeeded();
  await check("plate-chart");
  await primary.scrollIntoViewIfNeeded();
  await check("plate-results");
  await page.locator("#expBack").click();
  await page.getByRole("link", { name: "Synthetic angle comparison" }).click();
  await wait("#expResults", "equal steps");
  assert.equal(await page.locator("#expResults a[download]").count(), 4);
  const inspect = page.locator("#resultPlot input");
  await inspect.press("ArrowRight");
  assert.equal(await inspect.inputValue(), "1");
  await page
    .locator("#resultPlot select")
    .selectOption({ label: "Signed error by reference" });
  await page.locator("#resultPlot svg circle").first().waitFor();
  await page.locator("#resultPlot svg").click();
  await page.locator("#resultPlot").scrollIntoViewIfNeeded();
  await check("analysis");
  const [fresh] = await Promise.all([
    page.waitForResponse(/\/experiments\/\d+\/analysis\?timezone=/),
    click("Recalculate"),
  ]);
  assert(fresh.ok(), "Recalculation request failed");
  await wait("#expResults", "equal steps");
  const result = await fresh.json();
  assert.equal(
    await page.locator('#expResults > [role="status"]').innerText(),
    result.availability,
  );
  assert(
    (
      await page.locator("#expResults a[download]").first().getAttribute("href")
    ).includes(result.dataset_id),
  );
  await page.locator("#expBack").click();
  await start("EXP-02");
  const input = page.locator("#expConfirm input[name=value]");
  for (const [v, h] of [
    [0, "0.00"],
    [0.5, "2.62"],
    [1, "5.24"],
    [2, "10.47"],
    [3, "15.70"],
    [5, "26.15"],
  ]) {
    await input.fill(String(v));
    await wait("#expConfirm", h + " mm");
  }
  await page.locator("#expConfirm select[name=unit]").selectOption("mm");
  await page.selectOption("#expConfirm select[name=provenance]", "estimated");
  await input.fill("301");
  await wait("#expConfirm", "Outside the board");
  assert(!(await input.evaluate((n) => n.validity.valid)));
  await input.fill("5.24");
  await wait("#expConfirm", "1.001°");
  await check("position");
  // A disconnected request must not confirm or automatically advance.
  await page.route("**/experiments/*/events", (route) => route.abort(), {
    times: 1,
  });
  await click("Confirm position");
  await wait("#expNotice", "Save unconfirmed");
  assert.equal(await input.inputValue(), "5.24");
  await click("Confirm position");
  await wait("#expPhase", "Settling");
  await page.reload();
  await wait("#expIntro", "Confirmed 5.24 mm");
  await wait("#expPhase", "Settling");
  await click("Leave position");
  await wait("#expIntro", "Step 2 of 7");
  assert.equal(await input.inputValue(), "");
  await click("Skip step");
  await wait("#expIntro", "Step 3 of 7");
  await page
    .locator("#expControls summary")
    .filter({ hasText: "Finish or abort" })
    .click();
  await click("Finish experiment");
  await wait("#expReview", "skipped");
  await wait("#expResults", "No retained measurements");
  await check("review");
  await page.locator("#expBack").click();
  await start("EXP-03");
  await click("Gentle table tap");
  await wait("#expList", "Gentle table tap");
  await click("Gentle table tap");
  await wait("#expNotice", "Recorded #3");
  await click("Start disturbance");
  await click("End disturbance");
  await wait("#expList", "Disturbance ended");
  await page
    .locator("#expControls summary")
    .filter({ hasText: "Record a marker" })
    .click();
  await page
    .locator("#expMark select[name=type]")
    .selectOption("retrospective");
  await page.locator("#expMark textarea").fill("<b>power restored</b>");
  await click("Record marker");
  await wait("#expList", "<b>power restored</b>");
  await check("markers");
  await page
    .locator("#expControls summary")
    .filter({ hasText: "Finish or abort" })
    .click();
  await click("Abort experiment");
  await wait("#expIntro", "aborted");
  await wait("#expResults", "Action windows");
  assert.equal(
    await page
      .locator("#expResults img, #expResults b:has-text('power restored')")
      .count(),
    0,
  );
  await page.locator("#expBack").click();
  await start("CUSTOM");
  await page.locator("#expMark input[name=label]").fill("Reference mass");
  await page.locator("#expMark input[name=value]").fill("15.5");
  await page.locator("#expMark input[name=unit]").fill("g");
  await page.locator("#expMark select[name=node]").selectOption("duo-s-01");
  await click("Record marker");
  await wait("#expList", "15.5 g");
  await page
    .locator("#expControls summary")
    .filter({ hasText: "Finish or abort" })
    .click();
  await click("Finish experiment");
  await wait("#expIntro", "completed");
  await page.locator("#expBack").click();
  await start("EXP-05B");
  await wait("#expLive", "Soil ADC");
  await page.locator("#expConfirm input[name=value]").fill("0");
  await click("Confirm action");
  await wait("#expIntro", "Confirmed 0 mL");
  await click("Finish step");
  await wait("#expIntro", "Step 2 of 6");
  await click("Confirm action");
  await wait("#expIntro", "Confirmed action · Unknown");
  await page
    .locator("#expControls summary")
    .filter({ hasText: "Finish or abort" })
    .click();
  await click("Abort experiment");
  await wait("#expIntro", "aborted");
  await wait("#expResults", "Initial soil mass · Unknown");
  await page.getByText("Add retrospective clarification").click();
  await page.fill("#expClarify textarea", "Actual mass unknown <synthetic>");
  await click("Append note");
  await wait("#expResults", "Actual mass unknown <synthetic>");
  assert.equal(await page.locator("#expResults synthetic").count(), 0);
  await page.locator("#expBack").click();
  await start("EXP-05A");
  await click("Applied 0 drops");
  await wait("#expIntro", "Confirmed 0 drops as suggested");
  await wait("#expPhase", "Settling");
  await click("Extend by 60 s");
  await wait("#expList", "Extended by 60 s");
  await click("Finish step");
  await wait("#expIntro", "Step 2 of 6");
  await click("Confirm action");
  await wait("#expIntro", "Confirmed action");
  await page
    .locator("#expControls summary")
    .filter({ hasText: "Finish or abort" })
    .click();
  await click("Abort experiment");
  await wait("#expReview", "Action only");
}
