import assert from "node:assert/strict";
import { expect } from "@playwright/test";
import { assertOverlay, saveSurface } from "./panel-surfaces.mjs";

const widths = [390, 1100, 1440];
const facets = {
  total_nodes: 12, scanned: 12, truncated: false,
  regions: ["us", "de", "jp"], protocols: ["http", "socks"],
  subscriptions: [{ id: "scroll-source", name: "Scroll source", enabled: true, node_count: 12 }],
};
const previews = [
  { matched: 0, scanned: 12, truncated: false, sample: [], excluded_by: {} },
  {
    matched: 12, scanned: 12, truncated: true,
    sample: Array.from({ length: 5 }, (_, index) => ({
      node_hash: `scroll-node-${index}`, display_tag: `Scroll sample ${index} with a readable node name`,
      region: "us", protocol: "http", subscription_names: ["Scroll source"],
    })),
    excluded_by: { REGION_FILTER: 8, PROTOCOL_FILTER: 3, QUALITY_REJECTED: 1 },
  },
  {
    matched: 1, scanned: 12, truncated: false,
    sample: [{ node_hash: "scroll-node", display_tag: "Short sample", region: "jp", protocol: "http", subscription_names: [] }],
    excluded_by: { REGION_FILTER: 11 },
  },
];

// Native checkboxes are visually hidden. Click their painted control, exactly
// as a user does; clicking the one-pixel input misses the focus-scroll defect.
function paintedCheckbox(checkbox) {
  return checkbox.locator("..").locator(".workspace-checkbox__control");
}

async function clickInPlace(page, control) {
  const box = await control.boundingBox();
  assert.ok(box, "the clicked control must have a bounding box");
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
}

async function geometry(dialog) {
  const reference = await dialog.locator("h2").first().boundingBox();
  assert.ok(reference, "the stable dialog heading must exist");
  return dialog.evaluate((element, referenceY) => {
    const body = element.querySelector(".workspace-drawer__body, .workspace-sheet__body");
    return {
      referenceY,
      scrollTop: body.scrollTop,
      maxScroll: body.scrollHeight - body.clientHeight,
      outerScrollTop: element.scrollTop,
      documentScrollTop: document.scrollingElement.scrollTop,
      previewHeight: element.querySelector(".workspace-scope-preview")?.getBoundingClientRect().height,
    };
  }, reference.y);
}

async function assertControlVisible(dialog, control, message) {
  const body = await dialog.locator(".workspace-drawer__body, .workspace-sheet__body").boundingBox();
  const box = await control.boundingBox();
  assert.ok(body && box && box.y >= body.y - 1 && box.y + box.height <= body.y + body.height + 1 &&
    box.x >= body.x - 1 && box.x + box.width <= body.x + body.width + 1,
  `${message}: clicked control left the visible body: ${JSON.stringify({ body, control: box })}`);
}

async function stableStep(page, dialog, label, action, { control, prepare = true, clamp = false, settle } = {}) {
  if (control && prepare) await control.scrollIntoViewIfNeeded(); // Explicit user scroll before the measurement.
  await page.waitForTimeout(200);
  if (control) await assertControlVisible(dialog, control, label + " before click");
  const before = await geometry(dialog);
  await dialog.evaluate((element) => {
    const heading = element.querySelector("h2");
    const body = element.querySelector(".workspace-drawer__body, .workspace-sheet__body");
    window.__dialogScrollTrace = { running: true, samples: [] };
    const trace = window.__dialogScrollTrace;
    const sample = () => {
      if (!trace.running || !element.isConnected) return;
      trace.samples.push({
        y: heading.getBoundingClientRect().y,
        scrollTop: body.scrollTop,
        previewHeight: element.querySelector(".workspace-scope-preview")?.getBoundingClientRect().height,
      });
      requestAnimationFrame(sample);
    };
    sample();
  });
  let samples;
  try {
    await action();
    // Covers the unchanged 500ms debounce plus the delayed preview response.
    await page.waitForTimeout(1600);
    if (settle) await settle();
  } finally {
    samples = await page.evaluate(() => {
      window.__dialogScrollTrace.running = false;
      return window.__dialogScrollTrace.samples;
    });
  }
  const after = await geometry(dialog);
  const displacement = Math.max(Math.abs(after.referenceY - before.referenceY), ...samples.map((row) => Math.abs(row.y - before.referenceY)));
  const heights = [before.previewHeight, after.previewHeight, ...samples.map((row) => row.previewHeight)].filter((value) => value !== undefined);
  const measurement = {
    label, viewport: page.viewportSize(), displacementPx: displacement,
    scrollTop: [before.scrollTop, after.scrollTop], outerScrollTop: [before.outerScrollTop, after.outerScrollTop],
    previewHeight: heights.length ? [Math.min(...heights), Math.max(...heights)] : undefined,
  };
  const message = JSON.stringify(measurement);
  console.log("SCROLL " + message);
  assert.ok(displacement <= 1, `reference moved ${displacement.toFixed(3)}px (limit 1px): ${message}`);
  assert.equal(after.outerScrollTop, 0, "focus must not scroll the dialog shell: " + message);
  assert.equal(after.documentScrollTop, before.documentScrollTop, "focus must not scroll the document: " + message);
  const expectedScroll = clamp ? Math.min(before.scrollTop, after.maxScroll) : before.scrollTop;
  assert.equal(after.scrollTop, expectedScroll, "body scrollTop must persist unless the content no longer supports it: " + message);
  if (!clamp) assert.ok(samples.every((row) => row.scrollTop === before.scrollTop), "body scrollTop changed transiently: " + message);
  if (before.scrollTop === 0) assert.equal(after.scrollTop, 0, "an unscrolled body must remain at zero: " + message);
  if (heights.length) assert.ok(Math.max(...heights) - Math.min(...heights) <= 1, "preview states must retain their reserved height: " + message);
  if (control) await assertControlVisible(dialog, control, message);
  await assertOverlay(page, dialog);
  return measurement;
}

async function choose(page, select, option) {
  await clickInPlace(page, select);
  await page.getByRole("option", { name: option }).click();
}

export function registerDialogScrollChecks(check) {
  check("scroll: platform creation keeps anchors, visible checkboxes and scrollTop through delayed previews", async ({ page, origin }) => {
    let phase = 0;
    let replies = 0;
    await page.route("**/api/v1/platforms/node-facets", (route) => route.fulfill({ json: facets }));
    await page.route("**/api/v1/platforms/preview-scope", async (route) => {
      const result = previews[phase];
      await new Promise((resolve) => setTimeout(resolve, 350));
      await route.fulfill(result ? { json: result } : { status: 503, json: { error: { code: "SCROLL_FIXTURE", message: "Synthetic preview failure" } } });
      replies++;
    });
    try {
      for (const viewport of [...widths.map((width) => ({ width, height: 900 })), { width: 1440, height: 2600 }]) {
        phase = 0;
        await page.setViewportSize(viewport);
        await page.goto(origin + "/ui/ops/platforms");
        await page.getByRole("button", { name: "新建平台", exact: true }).first().click();
        const dialog = page.getByRole("dialog", { name: "新建平台", exact: true });
        const preview = dialog.locator(".workspace-scope-preview");
        await expect(preview).toContainText("匹配 0 个节点");
        await expect(preview).toHaveAttribute("aria-live", "polite");
        assert.equal((await geometry(dialog)).scrollTop, 0);
        for (const [index, country] of ["US", "DE", "JP"].entries()) {
          phase = (index + 1) % previews.length;
          const checkbox = dialog.getByRole("group", { name: "region", exact: true }).getByRole("checkbox", { name: country, exact: true });
          const control = paintedCheckbox(checkbox);
          const previousReplies = replies;
          await stableStep(page, dialog, `platform region ${country}`, () => clickInPlace(page, control), {
            control,
            settle: async () => {
              await expect.poll(() => replies).toBeGreaterThan(previousReplies);
              await expect(preview).toContainText(phase === 1 ? "匹配 ≥ 12" : `匹配 ${previews[phase].matched} 个节点`);
              await expect(checkbox).toBeChecked();
            },
          });
          if (viewport.height === 2600) assert.equal((await geometry(dialog)).scrollTop, 0, "the tall viewport must exercise every checkbox without any body scrolling");
        }
        const unlock = dialog.getByRole("button", { name: /^服务可达要求/ });
        await stableStep(page, dialog, "platform expand unlock requirements", () => clickInPlace(page, unlock), { control: unlock });
        const add = dialog.getByRole("combobox", { name: "添加服务可达要求", exact: true });
        await stableStep(page, dialog, "platform add unlock requirement", () => choose(page, add, /chatgpt/i), { control: add });
        await expect(dialog.getByRole("combobox", { name: "要求的结果", exact: true })).toHaveCount(0);
        if (viewport.height === 2600) assert.equal((await geometry(dialog)).scrollTop, 0);

        phase = 1;
        const protocol = paintedCheckbox(dialog.getByRole("group", { name: "protocol", exact: true }).getByRole("checkbox").first());
        await stableStep(page, dialog, "platform protocol and crowded preview", () => clickInPlace(page, protocol), {
          control: protocol, settle: () => expect(preview).toContainText("匹配 ≥ 12"),
        });
        assert.equal(await preview.locator(".workspace-scope-preview__sample .workspace-query-badge").count(), previews[1].sample.length, "all preview samples must remain rendered");
        await preview.focus();
        await preview.press("End");
        await expect(preview).toContainText("被排除的原因");
        // Chromium may apply End-key scrolling asynchronously. Wait for the
        // scroll to settle before asserting, while still requiring real scroll
        // progress whenever the preview overflows.
        await expect.poll(() => preview.evaluate((element) =>
          element.scrollHeight <= element.clientHeight || element.scrollTop > 0)).toBe(true);
        assert.ok(await preview.evaluate((element) => element.scrollHeight <= element.clientHeight || element.scrollTop > 0), "overflowing preview information must remain keyboard scrollable");

        await unlock.scrollIntoViewIfNeeded();
        await unlock.click();
        await page.waitForTimeout(200);
        await dialog.locator(".workspace-drawer__body").evaluate((body) => { body.scrollTop = body.scrollHeight; });
        const bottom = await geometry(dialog);
        assert.equal(bottom.scrollTop, bottom.maxScroll, "the shrink regression must start at the actual body bottom");
        phase = 0;
        const subscription = paintedCheckbox(dialog.getByRole("group", { name: "subscription", exact: true }).getByRole("checkbox").first());
        await stableStep(page, dialog, "platform preview shrinks at body bottom", () => clickInPlace(page, subscription), {
          control: subscription, prepare: false, settle: () => expect(preview).toContainText("匹配 0 个节点"),
        });
        phase = 3;
        const secondProtocol = paintedCheckbox(dialog.getByRole("group", { name: "protocol", exact: true }).getByRole("checkbox").nth(1));
        await stableStep(page, dialog, "platform preview failure retains its space", () => clickInPlace(page, secondProtocol), {
          control: secondProtocol, settle: () => expect(preview).toContainText("预览失败", { timeout: 10000 }),
        });
        await saveSurface(page, "dialog-scroll-platform");
        await page.keyboard.press("Escape");
      }
    } finally {
      await page.unrouteAll({ behavior: "wait" });
      await page.setViewportSize({ width: 1440, height: 900 });
    }
  });

  check("scroll: job condition switches preserve the anchor and only clamp exhausted body scroll", async ({ page, origin }) => {
    try {
      for (const viewport of [...widths.map((width) => ({ width, height: 900 })), { width: 390, height: 568 }]) {
        await page.setViewportSize(viewport);
        await page.goto(origin + "/ui/ops/jobs");
        await page.getByRole("button", { name: "新建任务", exact: true }).first().click();
        const dialog = page.getByRole("dialog", { name: "新建检测任务", exact: true });
        const toggle = dialog.getByRole("switch", { name: /全部节点/ });
        await stableStep(page, dialog, "jobs show conditional node hashes", () => clickInPlace(page, toggle), { control: toggle });
        await expect(dialog.getByRole("textbox", { name: /节点哈希/ })).toBeVisible();
        if (viewport.height === 568) {
          // Keep keyboard focus on the switch, scroll deliberately, then collapse
          // with Space. A genuinely shorter body may clamp to its new maximum.
          await toggle.focus();
          await dialog.locator(".workspace-drawer__body").evaluate((body) => { body.scrollTop = body.scrollHeight; });
          assert.ok((await geometry(dialog)).scrollTop > 0, "the short viewport must exercise nonzero scroll clamping");
          await stableStep(page, dialog, "jobs collapse clamps insufficient content", () => page.keyboard.press("Space"), { clamp: true });
          await assertControlVisible(dialog, toggle, "collapsed job switch");
        } else {
          await stableStep(page, dialog, "jobs hide conditional node hashes", () => clickInPlace(page, toggle), { control: toggle });
        }
        await expect(dialog.getByRole("textbox", { name: /节点哈希/ })).toHaveCount(0);
        const force = dialog.getByRole("switch", { name: /忽略缓存证据/ });
        await stableStep(page, dialog, "jobs ignore cached evidence", () => clickInPlace(page, force), { control: force });
        await expect(force).toHaveAttribute("data-state", "checked");
        await saveSurface(page, "dialog-scroll-jobs");
        await page.keyboard.press("Escape");
      }
    } finally { await page.setViewportSize({ width: 1440, height: 900 }); }
  });

  check("scroll: inline platform checkbox focus preserves the page and the visible control", async ({ page, origin, context }) => {
    const { items } = await (await context.request.get(origin + "/api/v1/platforms?limit=1")).json();
    assert.ok(items.length);
    for (const width of widths) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(origin + `/ui/ops/platforms/${items[0].id}?tab=config`);
      const form = page.locator("#platform-edit-form");
      await expect(form).toBeVisible();
      assert.equal(await page.getByRole("dialog").count(), 0, "platform editing is an inline form");
      const checkbox = form.getByRole("group", { name: "ip_type", exact: true }).getByRole("checkbox").first();
      const control = paintedCheckbox(checkbox);
      await control.scrollIntoViewIfNeeded();
      await page.waitForTimeout(300);
      const before = await control.boundingBox();
      const scrollTop = await page.evaluate(() => document.scrollingElement.scrollTop);
      await clickInPlace(page, control);
      await page.waitForTimeout(1600);
      const after = await control.boundingBox();
      const displacement = Math.abs(after.y - before.y);
      console.log("SCROLL " + JSON.stringify({ label: "platform inline checkbox", viewport: page.viewportSize(), displacementPx: displacement, documentScrollTop: [scrollTop, await page.evaluate(() => document.scrollingElement.scrollTop)] }));
      assert.ok(displacement <= 1, `inline checkbox moved ${displacement.toFixed(3)}px (limit 1px)`);
      assert.equal(await page.evaluate(() => document.scrollingElement.scrollTop), scrollTop);
      assert.ok(after.y >= 0 && after.y + after.height <= 900, "the inline checkbox must stay visible");
    }
    await page.setViewportSize({ width: 1440, height: 900 });
  });

  check("scroll: small confirmations center on open and remain anchored after an error", async ({ page, origin, context }) => {
    const { items } = await (await context.request.get(origin + "/api/v1/platforms?limit=1")).json();
    assert.ok(items.length);
    const pattern = `**/api/v1/platforms/${items[0].id}/leases*`;
    await page.route(pattern, (route) => route.request().method() === "DELETE"
      ? route.fulfill({ status: 503, json: { error: { code: "SCROLL_FIXTURE", message: "Synthetic confirmation failure" } } })
      : route.continue());
    try {
      for (const width of widths) {
        await page.setViewportSize({ width, height: 900 });
        await page.goto(origin + `/ui/ops/platforms/${items[0].id}?tab=ops`);
        await page.getByRole("button", { name: "清除全部", exact: true }).click();
        const dialog = page.getByRole("dialog");
        await expect(dialog).toBeVisible();
        await page.waitForTimeout(250);
        const box = await dialog.boundingBox();
        assert.ok(Math.abs(box.y + box.height / 2 - 450) <= 1, "a small confirmation must open vertically centered");
        assert.ok(box.width <= 480 + 1, "the small confirmation must retain its compact width");
        const confirm = dialog.getByRole("button", { name: "确认清除", exact: true });
        await stableStep(page, dialog, "small confirmation error", () => confirm.click(), {
          settle: () => expect(dialog.locator(".workspace-form-error")).toBeVisible(),
        });
        await saveSurface(page, "dialog-scroll-confirmation");
        await page.keyboard.press("Escape");
      }
    } finally {
      await page.unroute(pattern);
      await page.setViewportSize({ width: 1440, height: 900 });
    }
  });
}
