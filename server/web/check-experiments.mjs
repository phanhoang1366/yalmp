import { strict as assert } from "node:assert";

// Runs inside check-maintenance's isolated, authenticated loopback preview.
export async function checkExperiments(page, origin, check) {
  const click = async (name) =>
    page.getByRole("button", { name, exact: true }).click();
  const wait = async (selector, text) =>
    page.locator(selector).getByText(text).first().waitFor();
  const start = async (template) => {
    await page.locator("#expStart select").selectOption(template);
    await page.locator("#expStart input[name=name]").fill("<img src=x> board");
    await click("Start experiment");
    await wait("#expIntro", "<img src=x> board");
    assert.equal(await page.locator("#expIntro img").count(), 0);
  };
  await page.goto(origin + "/#experiments");
  await wait("#expLive", "duo-s-01");
  await wait("#expLive", "iphone6s-01");
  await wait("#expLive", "Stale");
  assert.equal(await page.locator("#expStart select option").count(), 9);
  await check("new-run");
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
  await click("Recalculate");
  await wait("#expResults", "equal steps");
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
  await page.locator("#expConfirm select").selectOption("mm");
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
  await page
    .locator("#expControls summary")
    .filter({ hasText: "Finish or abort" })
    .click();
  await click("Abort experiment");
  await wait("#expIntro", "aborted");
}
