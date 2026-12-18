import assert from "node:assert/strict";
import { expect } from "@playwright/test";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { assertOverlay, saveSurface } from "./panel-surfaces.mjs";

const nodes = "/ui/ops/nodes";
const platforms = "/ui/ops/platforms";
const screenshotDir = process.env.PRISM_NODE_UI_SCREENSHOT_DIR ?? process.env.PRISM_UI_SCREENSHOT_DIR;
const isNodes = (response) => new URL(response.url()).pathname === "/api/v1/nodes";
async function visit(page, origin, query = "") {
  const [response] = await Promise.all([
    page.waitForResponse(isNodes),
    page.goto(origin + nodes + query),
  ]);
  assert.equal(response.status(), 200);
  await page.getByRole("heading", { name: "节点", exact: true }).waitFor();
}
async function choose(page, label, option) {
  await page.getByRole("combobox", { name: label, exact: true }).click();
  await page.getByRole("option", { name: option, exact: true }).click();
}
async function changed(page, action) {
  let response;
  try {
    [response] = await Promise.all([page.waitForResponse(isNodes), action()]);
  } catch (error) {
    throw new Error(`Node list did not refresh at ${new URL(page.url()).search}: ${error.message}`);
  }
  assert.equal(response.status(), 200, `node filter rejected: ${new URL(response.url()).search}`);
  const body = await response.json();
  const rows = page.locator(".workspace-node-list .workspace-object-row");
  await expect.poll(async () => {
    const texts = await rows.allTextContents();
    return texts.length === body.items.length && body.items.every((node, index) => {
      const tag = node.tags[0];
      const name = tag ? tag.tag.slice(tag.subscription_name.length + 1) : node.node_hash.slice(0, 12);
      return texts[index]?.includes(name) ?? false;
    });
  }).toBe(true);
  return { body, query: new URL(response.url()).searchParams };
}

async function expandQualityFilters(page) {
  const trigger = page.getByRole("button", { name: /质量、能力与检测/ });
  if (await trigger.getAttribute("aria-expanded") === "false") await trigger.click();
}

async function installGeminiEvidenceFixture(page) {
  await page.route("**/api/v1/nodes**", async (route) => {
    const url = new URL(route.request().url());
    url.searchParams.delete("check");
    url.searchParams.delete("capability");
    const response = await route.fetch({ url: url.toString() });
    const body = await response.json();
    const withEvidence = (node) => ({
      ...node,
      intel: { ...node.intel, checks: { ...node.intel?.checks, gemini: "available" } },
    });
    await route.fulfill({
      response,
      json: body.items ? { ...body, items: body.items.map(withEvidence) } : withEvidence(body),
    });
  });
}

export function registerNodePlatformChecks(check) {
  check("regression: source filtering is visible while node rows and details show business facts", async ({ page, origin }) => {
    try {
      for (const width of [390, 1100, 1440, 2560]) {
        await page.setViewportSize({ width, height: 900 });
        await visit(page, origin);
        const row = page.locator(".workspace-node-list .workspace-object-row").first();
        await expect(row).toContainText("Local Alpha");
        await expect(row).toContainText("HTTP");
        await expect(row).toContainText("纯净度");
        await expect(page.getByRole("combobox", { name: "来源订阅", exact: true })).toBeVisible();
        const forbidden = /UI_Local|无订阅来源|订阅来源|来源与标签|数据来源|技术来源|网络字段来源|来源发现|等待来源数据|供应商声明|MEASUREMENT_DISABLED|provider=|IPPure|IPPURE_|fraudScore/;
        assert.doesNotMatch(await page.locator(".workspace-node-list").innerText(), forbidden);
        await row.focus();
        await row.press("Enter");
        const dialog = page.getByRole("dialog");
        await expect(dialog).toBeVisible({ timeout: 15000 });
        await assertOverlay(page, dialog);
        assert.ok(await dialog.locator(".workspace-node-detail__identity > .workspace-status").evaluate((element) => {
          const label = element.lastElementChild;
          return label && element.scrollWidth <= element.clientWidth + 1 && label.scrollWidth <= label.clientWidth + 1;
        }), "the node status must remain readable on mobile");
        assert.doesNotMatch(await dialog.innerText(), forbidden);
        await expect(dialog.getByRole("heading", { name: "节点标签", exact: true })).toBeVisible();
        await saveSurface(page, "node-centered-dialog");
        await dialog.getByRole("button", { name: "打开完整页面", exact: true }).click();
        await expect(page.getByRole("heading", { name: "节点属性", exact: true })).toBeVisible();
        assert.doesNotMatch(await page.locator("main").innerText(), forbidden);
        await saveSurface(page, "node-business-facts");
      }
    } finally { await page.setViewportSize({ width: 1440, height: 900 }); }
  });

  check("regression: lease labels omit subscription prefixes on both workspaces", async ({ page, origin, context }) => {
    const { items } = await (await context.request.get(origin + "/api/v1/platforms?limit=1")).json();
    const platform = items[0];
    const lease = {platform_id:platform.id,platform_name:platform.name,account:"lease-label-account",node_hash:"lease-label-node",node_tag:"Internal source/Local Alpha",egress_ip:"192.0.2.20",expiry:new Date(Date.now() + 3_600_000).toISOString(),last_accessed:new Date().toISOString()};
    const ownPattern = "**/api/v1/me/leases";
    const platformPattern = `**/api/v1/platforms/${platform.id}/leases?**`;
    await page.route(ownPattern, (route) => route.fulfill({json:{items:[lease]}}));
    await page.route(platformPattern, (route) => route.fulfill({json:{items:[lease],total:1,limit:50,offset:0}}));
    try {
      for (const width of [390, 1440]) {
        await page.setViewportSize({width,height:900});
        await page.goto(origin + "/ui/me/leases");
        const row = page.locator(".workspace-object-row").filter({hasText:lease.account});
        await expect(row).toContainText("Local Alpha");
        assert.doesNotMatch(await row.innerText(), /Internal source/);
        await row.press("Enter");
        const dialog = page.getByRole("dialog");
        await assertOverlay(page, dialog);
        await expect(dialog).toContainText("Local Alpha");
        assert.doesNotMatch(await dialog.innerText(), /Internal source/);
        await page.keyboard.press("Escape");
        await page.goto(origin + `${platforms}/${platform.id}?tab=ops`);
        const platformRow = page.locator(".workspace-lease-list .workspace-object-row");
        await expect(platformRow).toContainText("Local Alpha");
        assert.doesNotMatch(await platformRow.innerText(), /Internal source/);
        await saveSurface(page, "lease-node-labels");
      }
    } finally {
      await page.unroute(ownPattern);
      await page.unroute(platformPattern);
      await page.setViewportSize({width:1440,height:900});
    }
  });

  check("regression: node filters share one panel with keyboard controlled optional criteria", async ({ page, origin }) => {
    await visit(page, origin);
    const panel = page.locator(".workspace-node-filters");
    await expect(panel).toHaveCount(1);
    await expect(panel.locator(".workspace-card, details")).toHaveCount(0);
    for (const label of ["出口 IP", "延迟下限（ms，含）", "延迟上限（ms，不含）"]) {
      await expect(panel.getByLabel(label, { exact: true })).toBeVisible();
    }
    const trigger = panel.getByRole("button", { name: /质量、能力与检测/ });
    if (await trigger.getAttribute("aria-expanded") === "true") await trigger.click();
    await expect(trigger).toHaveAttribute("aria-expanded", "false");
    await trigger.focus();
    await trigger.press("Enter");
    await expect(trigger).toHaveAttribute("aria-expanded", "true");
    await trigger.press("Enter");
    await expect(trigger).toHaveAttribute("aria-expanded", "false");
  });

  check("regression: main node filters expose pool-backed candidates and preserve manual latency filters", async ({ page, origin, context }) => {
    await visit(page, origin, "?size=20");
    const facets = await (await context.request.get(origin + "/api/v1/platforms/node-facets")).json();
    for (const label of ["协议", "来源订阅", "出口测得状态"]) await expect(page.getByRole("combobox", { name: label, exact: true })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "出口探测地区", exact: true })).toHaveCount(facets.regions.length ? 1 : 0);
    await expect(page.getByRole("combobox", { name: "快捷区间", exact: true })).toHaveCount(facets.latency_presets.length ? 1 : 0);
    await expect(page.getByRole("button", { name: /质量、能力与检测/ })).toHaveAttribute("aria-expanded", "false");
    const sources = await (await context.request.get(origin + "/api/v1/subscriptions?limit=1000")).json();
    const source = sources.items.find((item) => item.name === "UI_Local");
    assert.ok(source);
    let result = await changed(page, () => choose(page, "来源订阅", source.name));
    assert.equal(result.query.get("subscription_id"), source.id);
    await expect(page.locator(".workspace-active-filters")).toContainText("来源订阅: UI_Local");
    const latencyLabels = { excellent: "优质 <150 ms", usable: "可用 <300 ms", slow: "较慢 ≥300 ms" };
    if (facets.latency_presets.length) {
      const candidate = facets.latency_presets[0];
      await choose(page, "快捷区间", latencyLabels[candidate]);
      const selectedQuery = new URL(page.url()).searchParams;
      if (candidate === "excellent") assert.equal(selectedQuery.get("latency_max"), "150");
      if (candidate === "usable") assert.equal(selectedQuery.get("latency_max"), "300");
      if (candidate === "slow") assert.equal(selectedQuery.get("latency_min"), "300");
      await choose(page, "快捷区间", "自定义区间");
    }
    result = await changed(page, () => page.getByLabel("延迟下限（ms，含）", { exact: true }).fill("100.5"));
    assert.equal(result.query.get("latency_min"), "100.5");
    result = await changed(page, () => page.getByLabel("延迟上限（ms，不含）", { exact: true }).fill("150"));
    assert.equal(result.query.get("latency_max"), "150");
    await expect(page.getByLabel("延迟下限（ms，含）", { exact: true })).toHaveValue("100.5");
    await expect(page.getByLabel("延迟上限（ms，不含）", { exact: true })).toHaveValue("150");
    await expect(page.getByRole("button", { name: /批量拉取情报/ })).toBeDisabled();
    const egressOption = facets.has_egress_ip[0];
    const egressLabel = egressOption ? "有出口 IP" : "无出口 IP";
    result = await changed(page, () => choose(page, "出口测得状态", egressLabel));
    assert.equal(result.query.get("has_egress_ip"), String(egressOption));
    const [exportResponse] = await Promise.all([
      page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/nodes/export"),
      page.getByRole("button", { name: "导出", exact: true }).click(),
    ]);
    assert.equal(exportResponse.status(), 200);
    const exportQuery = new URL(exportResponse.url()).searchParams;
    assert.equal(exportQuery.get("latency_min"), "100.5");
    assert.equal(exportQuery.get("latency_max"), "150");
    assert.equal(exportQuery.get("has_egress_ip"), String(egressOption));
    await page.getByRole("button", { name: "清除全部", exact: true }).click();
    await expect(page).toHaveURL(origin + nodes + "?size=20");
    await expect(page.locator(".workspace-node-list .workspace-object-row")).toHaveCount(2);
    const cleared = new URL(page.url()).searchParams;
    assert.equal(cleared.get("size"), "20");
    for (const key of ["latency_min", "latency_max", "has_egress_ip"]) assert.equal(cleared.has(key), false);
    try {
      for (const width of [390, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), "filter controls overflow horizontally");
        await saveSurface(page, "node-main-filters");
      }
    } finally { await page.setViewportSize({ width: 1440, height: 900 }); }
  });

  check("regression: egress constraints and location evidence remain aligned in the same panel", async ({ page, origin, context }) => {
    const facetsResponse = await context.request.get(origin + "/api/v1/platforms/node-facets");
    const facets = await facetsResponse.json();
    await visit(page, origin);
    await expect(page.getByRole("combobox", { name: "情报确认国家", exact: true })).toHaveCount(0);
    const egressControl = page.getByRole("combobox", { name: "出口测得状态", exact: true });
    if (facets.has_egress_ip.length) {
      await egressControl.click();
      const candidateLabels = (await page.getByRole("listbox").getByRole("option").allTextContents()).filter((text) => text !== "全部");
      await page.keyboard.press("Escape");
      const expectedLabels = facets.has_egress_ip.map((value) => value ? "有出口 IP" : "无出口 IP");
      assert.deepEqual(candidateLabels, expectedLabels, "egress status candidates must exactly match the live node facets");
    } else {
      await expect(egressControl).toHaveCount(0);
    }
    let result = await changed(page, () => page.getByLabel("出口 IP", { exact: true }).fill("[IP]"));
    assert.ok(result.query.get("egress_ip"));
    assert.equal(result.query.get("has_egress_ip"), "true");
    await expect(egressControl).toContainText("有出口 IP");
    const exactIpChip = page.getByLabel("当前筛选").getByRole("button", { name: /精确出口 IP:/ });
    await expect(exactIpChip).toHaveCount(1);
    await page.getByLabel("当前筛选").getByRole("button", { name: /出口测得状态: 有出口 IP/ }).click();
    await expect.poll(() => new URL(page.url()).searchParams.get("has_egress_ip")).toBeNull();
    await expect(page.getByLabel("出口 IP", { exact: true })).toHaveValue("[IP]");
    await expect(exactIpChip).toHaveCount(1);
    if (facets.has_egress_ip.includes(false)) {
      await choose(page, "出口测得状态", "无出口 IP");
      await expect.poll(() => new URL(page.url()).searchParams.get("has_egress_ip")).toBe("false");
      assert.equal(new URL(page.url()).searchParams.has("egress_ip"), false);
      await expect(page.getByLabel("出口 IP", { exact: true })).toHaveValue("");
    }
    const regionControl = page.getByRole("combobox", { name: "出口探测地区", exact: true });
    if (facets.regions.length) {
      await regionControl.click();
      const regionOptions = (await page.getByRole("listbox").getByRole("option").allTextContents()).filter((text) => text !== "全部国家 / 地区");
      await page.keyboard.press("Escape");
      assert.equal(regionOptions.length, facets.regions.length, "region selector must expose exactly the node-pool candidates");
      await visit(page, origin);
      result = await changed(page, () => choose(page, "出口探测地区", regionOptions[0]));
      assert.ok(result.body.total > 0, `region candidate ${regionOptions[0]} must match a fixture node`);
    } else {
      await expect(regionControl).toHaveCount(0);
    }
    await visit(page, origin, "?region=jp&country=JP");
    await expect(page.getByRole("combobox", { name: "出口探测地区", exact: true })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "情报确认国家", exact: true })).toBeVisible();
    await expect(page.locator(".workspace-active-filters")).toContainText("JP");
    assert.equal(new URL(page.url()).searchParams.get("region"), "jp");
    assert.equal(new URL(page.url()).searchParams.get("country"), "JP");
    await page.locator(".workspace-filter-chip").filter({ hasText: "情报确认国家:" }).getByRole("button").click();
    await expect.poll(() => new URL(page.url()).searchParams.has("country")).toBe(false);
    assert.equal(new URL(page.url()).searchParams.get("region"), "jp");
    await expect(page.locator(".workspace-filter-chip").filter({ hasText: "情报确认国家:" })).toHaveCount(0);
    const response = await context.request.get(origin + "/api/v1/nodes?" + new URL(page.url()).searchParams);
    assert.equal(response.status(), 200);
    const actual = await response.json();
    await expect(page.locator(".workspace-node-list .workspace-object-row")).toHaveCount(actual.items.length);
  });

  check("regression: excluded regions are editable criteria and survive platform save", async ({ page, origin, context }) => {
    const csrf = (await context.cookies()).find((cookie) => cookie.name === "prism_csrf");
    const headers = { "X-Prism-CSRF": decodeURIComponent(csrf.value) };
    const response = await context.request.post(origin + "/api/v1/platforms", { headers, data: { name: "RegionExclusionEditor", region_filters: ["jp", "!hk"], quality_policy: { required_checks: { gemini: "available" } } } });
    assert.equal(response.status(), 201);
    const platform = await response.json();
    try {
      await page.goto(origin + platforms + "/" + platform.id + "?tab=config");
      const requirement = page.getByRole("button", { name: /^服务可达要求/ });
      await expect(requirement).toHaveAttribute("aria-expanded", "true");
      await expect(page.getByRole("combobox", { name: "要求的结果", exact: true })).toHaveCount(0);
      const exclusions = page.getByRole("group", { name: "排除地区", exact: true });
      await expect(exclusions.getByRole("checkbox", { name: /^HK/ })).toBeChecked();
      await exclusions.scrollIntoViewIfNeeded();
      await saveSurface(page, "platform-region-exclusions");
      await exclusions.getByRole("checkbox", { name: /^HK/ }).click();
      await exclusions.getByRole("checkbox", { name: /^JP/ }).check();
      const [result] = await Promise.all([
        page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/platforms/" + platform.id && reply.request().method() === "PATCH"),
        page.getByRole("button", { name: "保存配置", exact: true }).click(),
      ]);
      assert.equal(result.status(), 200);
      assert.deepEqual(result.request().postDataJSON().region_filters, ["jp", "!jp"]);
      await page.reload();
      await expect(page.getByRole("group", { name: "排除地区", exact: true }).getByRole("checkbox", { name: /^JP/ })).toBeChecked();
      await expect(page.getByRole("button", { name: /^服务可达要求/ })).toHaveAttribute("aria-expanded", "true");
      await page.locator(".workspace-unlock-requirements").getByRole("button", { name: "移除服务 Gemini", exact: true }).click();
      await expect(page.getByRole("button", { name: /^服务可达要求/ })).toHaveAttribute("aria-expanded", "true");
      await expect(page.getByRole("combobox", { name: "添加服务可达要求", exact: true })).toBeFocused();
    } finally { assert.ok((await context.request.delete(origin + "/api/v1/platforms/" + platform.id, { headers })).ok()); }
  });

  for (const label of ["健康状态", "质量状态", "IP 类型", "纯净度状态", "纯净度等级", "判定", "最低置信度", "原生 IP"]) {
    check(`regression: ${label} candidates match the current node facets and API`, async ({ page, origin, context }) => {
      await visit(page, origin);
      const facets = await (await context.request.get(origin + "/api/v1/platforms/node-facets")).json();
      const facetValues = {
        "健康状态": facets.health_statuses,
        "质量状态": facets.quality_states,
        "IP 类型": facets.ip_types,
        "纯净度状态": facets.purity_states,
        "纯净度等级": facets.purity_bands,
        "判定": facets.verdicts,
        "最低置信度": facets.confidences,
        "原生 IP": facets.native_values,
      }[label];
      await expandQualityFilters(page);
      const control = page.getByRole("combobox", { name: label, exact: true });
      if (!facetValues.length) {
        await expect(control).toHaveCount(0);
        return;
      }
      await expect(control).toBeVisible();
      await control.click();
      const options = (await page.getByRole("listbox").getByRole("option").allTextContents()).filter((text) => !/^全部(?:（.*）)?$/.test(text) && !/^All(?: \(.*\))?$/.test(text));
      await page.keyboard.press("Escape");
      assert.equal(options.length, facetValues.length, `${label} must expose exactly the node-pool candidates (facets=${JSON.stringify(facetValues)}, options=${JSON.stringify(options)})`);
      for (const option of options) {
        await visit(page, origin);
        await expandQualityFilters(page);
        const result = await changed(page, () => choose(page, label, option));
        assert.ok(result.body.total > 0, `${label} candidate ${option} must match a node in the fixture pool`);
      }
    });
  }

  for (const label of ["协议", "出口探测地区", "情报确认国家", "出口测得状态", "快捷区间"]) {
    check(`regression: ${label} candidates match the current node facets and API`, async ({ page, origin, context }) => {
      await visit(page, origin);
      const facets = await (await context.request.get(origin + "/api/v1/platforms/node-facets")).json();
      const facetValues = {
        "协议": facets.protocols,
        "出口探测地区": facets.regions,
        "情报确认国家": facets.countries,
        "出口测得状态": facets.has_egress_ip,
        "快捷区间": facets.latency_presets,
      }[label];
      const control = page.getByRole("combobox", { name: label, exact: true });
      if (!facetValues.length) {
        await expect(control).toHaveCount(0);
        return;
      }
      await expect(control).toBeVisible();
      await control.click();
      const allLabels = ["全部国家 / 地区", "全部国家/地区", "全部国家 / 区域", "全部出口地区", "All countries / regions"];
      const options = (await page.getByRole("listbox").getByRole("option").allTextContents()).filter((text) => text !== "自定义区间" && text !== "Custom range" && !allLabels.includes(text) && !/^全部(?:（.*）)?$/.test(text) && !/^All(?: \(.*\))?$/.test(text));
      await page.keyboard.press("Escape");
      assert.equal(options.length, facetValues.length, `${label} must expose exactly the node-pool candidates (facets=${JSON.stringify(facetValues)}, options=${JSON.stringify(options)})`);
      for (const option of options) {
        await visit(page, origin);
        const result = await changed(page, () => choose(page, label, option));
        assert.ok(result.body.total > 0, `${label} candidate ${option} must match a node in the fixture pool`);
      }
    });
  }

  check("regression: legacy risk filters stay clearable without a risk selector", async ({ page, origin }) => {
    await visit(page, origin);
    await expandQualityFilters(page);
    const labels = ["IP 类型", "质量状态", "纯净度等级", "判定", "最低置信度", "原生 IP"];
    await expect(page.getByRole("combobox", { name: "风险等级", exact: true })).toHaveCount(0);
    const internalValues = /^(unknown|residential|mobile|business|wireless|datacenter|non_residential|conflicting|unobserved|pending|partial|valid|stale|unsupported|low|moderate|high|severe|review|excellent|clean|fair|mixed|poor|favorable|caution|high_risk|incomplete|medium)$/;
    for (const label of labels) {
      const control = page.getByRole("combobox", { name: label, exact: true });
      if (await control.count() === 0) continue;
      await page.getByRole("combobox", { name: label, exact: true }).click();
      const options = (await page.getByRole("option").allTextContents()).filter((text) => text !== "全部");
      await page.keyboard.press("Escape");
      assert.ok(options.length > 0, `${label} must have selectable options`);
      assert.ok(options.every((option) => !internalValues.test(option)), `${label} exposes an untranslated enum: ${options.join(", ")}`);
    }
  });

  check("regression: empty node facets hide candidate filters but preserve direct criteria", async ({ page, origin }) => {
    const emptyFacets = {
      total_nodes: 0, scanned: 0, truncated: false, regions: [], ip_types: [], purity_bands: [], protocols: [],
      quality_states: [], verdicts: [], confidences: [], countries: [], native_values: [], has_egress_ip: [],
      purity_states: [], latency_presets: [], checks: [], health_statuses: [], subscriptions: [],
    };
    await page.route("**/api/v1/platforms/node-facets", (route) => route.fulfill({ json: emptyFacets }));
    try {
      await visit(page, origin);
      for (const label of ["健康状态", "协议", "来源订阅", "出口探测地区", "情报确认国家", "出口测得状态", "快捷区间", "IP 类型", "质量状态", "纯净度状态", "纯净度等级", "判定", "最低置信度", "原生 IP", "平台能力"]) {
        await expect(page.getByRole("combobox", { name: label, exact: true })).toHaveCount(0);
      }
      await expect(page.getByLabel("搜索节点", { exact: true })).toBeVisible();
      await expect(page.getByLabel("出口 IP", { exact: true })).toBeVisible();
      await expect(page.getByLabel("延迟下限（ms，含）", { exact: true })).toBeVisible();
    } finally { await page.unroute("**/api/v1/platforms/node-facets"); }
  });

  check("regression: failed node facets have a visible retry path", async ({ page, origin }) => {
    let requests = 0;
    await page.route("**/api/v1/platforms/node-facets", async (route) => {
      requests += 1;
      await route.fulfill({ status: 503, json: { error: { code: "UNAVAILABLE", message: "Fixture unavailable" } } });
    });
    try {
      await visit(page, origin);
      await expect(page.getByRole("alert").filter({ hasText: "节点筛选候选项读取失败" })).toBeVisible();
      await page.getByRole("button", { name: "重试候选读取", exact: true }).click();
      await expect.poll(() => requests).toBeGreaterThan(1);
    } finally { await page.unroute("**/api/v1/platforms/node-facets"); }
  });

  check("regression: truncated node facets identify the scanned candidate scope", async ({ page, origin, context }) => {
    const response = await context.request.get(origin + "/api/v1/platforms/node-facets");
    assert.equal(response.status(), 200);
    const facets = await response.json();
    await page.route("**/api/v1/platforms/node-facets", (route) => route.fulfill({ json: { ...facets, truncated: true } }));
    try {
      await visit(page, origin);
      await expect(page.getByRole("status").filter({ hasText: /已扫描 \d+ \/ \d+ 个节点；候选项和计数仅覆盖已扫描范围。/ })).toBeVisible();
    } finally { await page.unroute("**/api/v1/platforms/node-facets"); }
  });

  check("regression: legacy risk filters keep a localized clearable chip", async ({ page, origin }) => {
    await visit(page, origin, "?risk_grade=high");
    await expect(page.getByRole("combobox", { name: "风险等级", exact: true })).toHaveCount(0);
    await expect(page.locator(".workspace-active-filters")).toContainText("风险: 较高风险");
    await page.locator(".workspace-filter-chip").filter({ hasText: "风险:" }).getByRole("button").click();
    await expect.poll(() => new URL(page.url()).searchParams.has("risk_grade")).toBe(false);
  });

  check("regression: computed node filter labels use the selected locale", async ({ page, origin, context, browser }) => {
    const isolated = await browser.newContext({ storageState: await context.storageState(), locale: "en-US" });
    await isolated.addInitScript(() => localStorage.setItem("prism.locale", "en-US"));
    const localePage = await isolated.newPage();
    try {
      const [response] = await Promise.all([
        localePage.waitForResponse(isNodes),
        localePage.goto(origin + nodes + "?protocol=direct&quality_state=partial&risk_grade=high"),
      ]);
      assert.equal(response.status(), 200);
      await expect(localePage.locator("html")).toHaveAttribute("lang", "en-US");
      await expect(localePage.getByRole("heading", { name: "Nodes", exact: true })).toBeVisible();
      await expect(localePage.locator(".workspace-active-filters")).toContainText("Protocol: Direct connection");
      await expect(localePage.locator(".workspace-active-filters")).toContainText("Quality: Assessment partially complete");
      await expect(localePage.locator(".workspace-active-filters")).toContainText("Risk: Higher risk");
    } finally { await isolated.close(); }
  });

  check("regression: probe time sends an RFC3339 instant", async ({ page, origin }) => {
    await visit(page, origin);
    await expandQualityFilters(page);
    const result = await changed(page, () => page.getByLabel("探测时间", { exact: true }).fill("2026-01-02T03:04"));
    assert.match(result.query.get("probed_since"), /T.*(?:Z|[+-]\d\d:\d\d)$/);
    assert.equal(result.body.total, 0);
  });

  check("regression: removing a legacy health chip clears its actual filter", async ({ page, origin }) => {
    await visit(page, origin, "?enabled=false");
    await changed(page, () => page.locator(".workspace-filter-chip button").first().click());
    assert.equal(new URL(page.url()).searchParams.has("enabled"), false);
    await expect(page.locator(".workspace-node-list .workspace-object-row")).toHaveCount(2);
  });

  check("regression: sorting changes field atomically and resets pagination", async ({ page, origin }) => {
    await visit(page, origin, "?sort=tag&order=desc");
    const { query } = await changed(page, () => choose(page, "排序字段", "连续失败"));
    assert.equal(query.get("sort_by"), "failure_count");
    assert.equal(query.get("sort_order"), "asc");
    assert.equal(query.get("offset"), "0");
  });

  check("regression: real node filters combine, return empty, clear and preserve URL state", async ({ page, origin }) => {
    await visit(page, origin);
    let result = await changed(page, () => page.getByLabel("搜索节点", { exact: true }).fill("Alpha"));
    assert.equal(result.body.total, 1);
    assert.match(result.body.items[0].display_tag, /Alpha/);
    await expandQualityFilters(page);
    result = await changed(page, () => choose(page, "协议", "HTTP"));
    assert.equal(result.body.total, 1);
    assert.equal(result.query.get("tag_keyword"), "Alpha");
    const emptyFilter = await changed(page, () => page.getByLabel("出口 IP", { exact: true }).fill("203.0.113.254"));
    assert.equal(emptyFilter.body.total, 0);
    assert.equal(emptyFilter.query.get("protocol"), "http");
    assert.equal(emptyFilter.query.get("tag_keyword"), "Alpha");
    await expect(page.getByText("没有匹配的节点", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "清除全部", exact: true }).click();
    await expect(page.locator(".workspace-node-list .workspace-object-row")).toHaveCount(2);
    assert.equal(new URL(page.url()).search, "");
  });


  check("regression: platform entry is a direct link with reversible history", async ({ page, origin }) => {
    await page.goto(origin + platforms + "?keyword=Default");
    const link = page.locator(".workspace-platform-list a.workspace-object-row").first();
    await expect(link).toHaveAttribute("href", /\/ops\/platforms\/[^/?]+$/);
    const href = await link.getAttribute("href");
    await link.focus();
    await page.keyboard.press("Enter");
    await page.waitForURL(origin + href);
    await expect(page.getByRole("tab", { name: "监控", exact: true })).toBeVisible();
    await expect(page.getByText("打开完整工作面", { exact: true })).toHaveCount(0);
    await page.getByRole("link", { name: "返回平台目录", exact: true }).click();
    await expect(page).toHaveURL(origin + platforms + "?keyword=Default");
    await page.goForward();
    await expect(page).toHaveURL(origin + href);
  });

  check("regression: invalid numeric filters cannot silently show unfiltered nodes", async ({ page, origin }) => {
    await visit(page, origin);
    await expandQualityFilters(page);
    await page.getByLabel("纯净度下限", { exact: true }).fill("-1");
    await expect(page.getByRole("alert").filter({ hasText: "纯净度" })).toBeVisible();
    await expect(page.locator(".workspace-node-list .workspace-object-row")).toHaveCount(0);
    await expect(page.getByRole("button", { name: "导出", exact: true })).toBeDisabled();
  });

  check("regression: a failed new filter cannot leave old rows looking like matches", async ({ page, origin }) => {
    await visit(page, origin);
    await page.route("**/api/v1/nodes?**", (route) => route.fulfill({ status: 503, json: { error: { code: "UNAVAILABLE", message: "Fixture unavailable" } } }));
    try {
      await page.getByLabel("搜索节点", { exact: true }).fill("no-match");
      await expect(page.locator(".workspace-node-list .workspace-object-row")).toHaveCount(0);
      await expect(page.getByText("节点数据读取失败", { exact: true })).toBeVisible({ timeout: 15000 });
    } finally { await page.unroute("**/api/v1/nodes?**"); }
  });

  check("regression: selecting Gemini previews available-only platform admission", async ({ page, origin, context }) => {
    const csrf = (await context.cookies()).find((cookie) => cookie.name === "prism_csrf");
    const headers = { "X-Prism-CSRF": decodeURIComponent(csrf.value) };
    const created = await context.request.post(origin + "/api/v1/platforms", { headers, data: { name: "GeminiPreviewEditor" } });
    assert.equal(created.status(), 201);
    const platform = await created.json();
    try {
      await page.goto(origin + platforms + `/${platform.id}?tab=config`);
      const unlockTrigger = page.getByRole("button", { name: /^服务可达要求/ });
      await expect(unlockTrigger).toBeVisible();
      if (await unlockTrigger.getAttribute("aria-expanded") === "false") await unlockTrigger.click();
      const preview = page.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/platforms/preview-scope" && response.request().postDataJSON()?.quality_policy?.required_checks?.gemini === "available");
      await choose(page, "添加服务可达要求", "Gemini");
      assert.equal((await preview).status(), 200);
      await expect(page.getByRole("combobox", { name: "要求的结果", exact: true })).toHaveCount(0);
      await expect(page.locator(".workspace-unlock-requirement")).toContainText("Gemini");
      await expect(page.locator(".workspace-unlock-requirement")).not.toContainText("可访问");
      await expect(page.locator(".workspace-unlock-requirement").getByRole("button", { name: "移除服务 Gemini", exact: true })).toBeVisible();
      await page.keyboard.press("Escape");
    } finally {
      assert.ok((await context.request.delete(origin + "/api/v1/platforms/" + platform.id, { headers })).ok());
    }
  });

  check("regression: platform candidates are pool-backed and selected legacy platforms remain clearable", async ({ page, origin, context }) => {
    const csrf = (await context.cookies()).find((cookie) => cookie.name === "prism_csrf");
    const headers = { "X-Prism-CSRF": decodeURIComponent(csrf.value) };
    const response = await context.request.post(origin + "/api/v1/platforms", { headers, data: { name: "Gemini" } });
    assert.equal(response.status(), 201);
    const platform = await response.json();
    try {
      await visit(page, origin);
      const routeControl = page.getByRole("combobox", { name: "路由平台", exact: true });
      if (await routeControl.count()) {
        await routeControl.click();
        const options = await page.getByRole("listbox").getByRole("option").allTextContents();
        await page.keyboard.press("Escape");
        assert.ok(!options.includes("Gemini"), "a platform with no routable nodes is not a live pool candidate");
      }
      await visit(page, origin, `?platform_id=${encodeURIComponent(platform.id)}`);
      await expect(routeControl).toContainText("Gemini");
      await expect(page.locator(".workspace-active-filters")).toContainText("平台: Gemini");
      await page.getByRole("button", { name: "清除全部", exact: true }).click();
      await expect(page).toHaveURL(origin + nodes);
      await expect(page.locator(".workspace-node-list .workspace-object-row")).toHaveCount(2);
    } finally { assert.ok((await context.request.delete(origin + `/api/v1/platforms/${platform.id}`, { headers })).ok()); }
  });

  check("regression: current service access is separate from the event history", async ({ page, origin, context }) => {
    const { items } = await (await context.request.get(origin + "/api/v1/nodes?limit=1")).json();
    const hash = items[0].node_hash;
    const intelRoute = `**/api/v1/intel/nodes/${hash}`;
    await page.route(intelRoute, (route) => route.fulfill({ json: {
      node_hash: hash, egress: {}, history: [], checks: [
        { check_id: "gemini", outcome: "available", observed_at_ns: Date.now() * 1e6, valid_until_ns: (Date.now() + 60000) * 1e6 },
        { check_id: "claude", outcome: "blocked", observed_at_ns: Date.now() * 1e6, valid_until_ns: (Date.now() + 60000) * 1e6 },
        { check_id: "google_captcha", outcome: "captcha", observed_at_ns: Date.now() * 1e6, valid_until_ns: (Date.now() + 60000) * 1e6 },
        { check_id: "netflix", outcome: "error", observed_at_ns: Date.now() * 1e6, valid_until_ns: (Date.now() + 60000) * 1e6 },
        { check_id: "tiktok", outcome: "unknown", observed_at_ns: Date.now() * 1e6, valid_until_ns: (Date.now() + 60000) * 1e6 },
        { check_id: "expired-check", outcome: "available", observed_at_ns: (Date.now() - 60000) * 1e6, valid_until_ns: (Date.now() - 1000) * 1e6 },
      ],
    } }));
    try {
      const intelResponse = page.waitForResponse((response) => new URL(response.url()).pathname === `/api/v1/intel/nodes/${hash}`);
      await page.goto(origin + nodes + `/${hash}`);
      assert.equal((await intelResponse).status(), 200);
      await expect(page.getByRole("heading", { name: "可达服务", exact: true })).toBeVisible();
      await expect(page.getByRole("listitem").filter({ hasText: "Gemini" })).toBeVisible();
      await expect(page.getByText(/(?:claude|google_captcha|netflix|tiktok|expired-check)：/)).toHaveCount(0);
      await expect(page.getByText("gemini：可访问", { exact: true })).toHaveCount(0);
      await expect(page.getByText("检测 gemini：网页可达（解锁未知）", { exact: true })).toHaveCount(0);
    } finally { await page.unroute(intelRoute); }
  });

  check("regression: Gemini evidence never becomes a full unlock claim in node details", async ({ page, origin }) => {
    await installGeminiEvidenceFixture(page);
    try {
      await visit(page, origin);
      await page.locator(".workspace-node-list .workspace-object-row").first().click();
      const dialog = page.getByRole("dialog");
      await expect(dialog.getByText("网页可达（解锁未知）", { exact: true })).toHaveCount(0);
      await expect(dialog.getByText("Gemini 当前仅检测网页可达性，完整解锁状态未知。", { exact: true })).toHaveCount(0);
    } finally { await page.unroute("**/api/v1/nodes**"); }
  });

  check("regression: legacy platform selection redirects directly", async ({ page, origin, context }) => {
    const { items } = await (await context.request.get(origin + "/api/v1/platforms?limit=1")).json();
    await page.goto(origin + platforms + `?selected=${items[0].id}`);
    await expect(page).toHaveURL(origin + platforms + `/${items[0].id}`);
    await expect(page.getByRole("tab", { name: "监控", exact: true })).toBeVisible();
  });

  check("regression: node detail back preserves the filtered inspector history", async ({ page, origin }) => {
    await visit(page, origin, "?tag_keyword=Alpha&sort=created_at&order=desc");
    await page.locator(".workspace-node-list .workspace-object-row").first().click();
    const previous = page.url();
    await page.getByRole("button", { name: "打开完整页面", exact: true }).click();
    await page.getByRole("link", { name: "返回列表", exact: true }).click();
    await expect(page).toHaveURL(previous);
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page).toHaveURL(origin + nodes + "?tag_keyword=Alpha&sort=created_at&order=desc");
  });

  check("regression: back navigation is top left at 390, 1100 and 1440", async ({ page, origin, context }) => {
    const { items: pool } = await (await context.request.get(origin + "/api/v1/nodes?limit=1")).json();
    const { items: services } = await (await context.request.get(origin + "/api/v1/platforms?limit=1")).json();
    const facetsRoute = "**/api/v1/platforms/node-facets";
    await page.route(facetsRoute, async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      const checks = new Map((body.checks ?? []).map((item) => [item.id, item]));
      for (const id of ["gemini", "netflix"]) {
        const current = checks.get(id);
        checks.set(id, { id, outcomes: [...new Set([...(current?.outcomes ?? []), "available"])] });
      }
      await route.fulfill({ response, json: { ...body, checks: [...checks.values()] } });
    });
    try {
      for (const width of [390, 1100, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        for (const [path, name, key] of [[`${platforms}/${services[0].id}`, "返回平台目录", "platform"], [`${nodes}/${pool[0].node_hash}`, "返回列表", "node"]]) {
          await page.goto(origin + path);
          const back = page.getByRole("link", { name, exact: true });
          await expect(back).toBeVisible();
          const box = await back.boundingBox();
          const title = await page.getByRole("heading", { level: 1 }).boundingBox();
          assert.ok(box.x <= title.x + 8, `${name} must align with the left title edge`);
          assert.ok(box.y < title.y, `${name} must precede the page title`);
          assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "no horizontal overflow");
          await expect(page.locator(".workspace-register-state")).toHaveCount(0);
          if (screenshotDir) {
            await mkdir(screenshotDir, { recursive: true });
            await page.screenshot({ path: join(screenshotDir, `regression-${key}-${width}.png`), fullPage: true });
          }
        }
        await visit(page, origin, "?check=gemini:available");
        await expandQualityFilters(page);
        await expect(page.getByRole("combobox", { name: "检测结果", exact: true })).toHaveCount(0);
        await expect(page.getByRole("combobox", { name: "服务可达筛选", exact: true })).toBeVisible();
        assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "expanded filters must fit");
        if (screenshotDir) {
          await page.screenshot({ path: join(screenshotDir, `regression-filters-${width}.png`), fullPage: true });
          await page.getByRole("combobox", { name: "服务可达筛选", exact: true }).scrollIntoViewIfNeeded();
          await page.getByRole("combobox", { name: "服务可达筛选", exact: true }).click();
          await page.screenshot({ path: join(screenshotDir, `regression-gemini-${width}.png`), fullPage: true });
          await page.keyboard.press("Escape");
        }
      }
    } finally {
      await page.unroute(facetsRoute);
      await page.setViewportSize({ width: 1440, height: 900 });
    }
  });

  check("regression: real pagination preserves intersections and resets on filter, size and clear", async ({ page, origin, context }) => {
    const csrf = (await context.cookies()).find((cookie) => cookie.name === "prism_csrf");
    const headers = { "X-Prism-CSRF": decodeURIComponent(csrf.value) };
    const created = await context.request.post(origin + "/api/v1/subscriptions", { headers, data: {
      name: "UI_Paging", source_type: "local", enabled: true, auto_intel: false,
      content: JSON.stringify({ outbounds: Array.from({ length: 25 }, (_, index) => ({ type: "http", tag: `Page ${String(index).padStart(2, "0")}`, server: "127.0.0.1", server_port: 20000 + index, tls: { enabled: true, server_name: "localhost" } })) }),
    } });
    assert.equal(created.status(), 201);
    const source = await created.json();
    const refreshed = await context.request.post(origin + `/api/v1/subscriptions/${source.id}/actions/refresh`, { headers });
    assert.ok(refreshed.ok());
    await expect.poll(async () => (await (await context.request.get(origin + `/api/v1/nodes?subscription_id=${source.id}`)).json()).total).toBe(25);
    try {
      await visit(page, origin, `?size=20&subscription_id=${source.id}&protocol=http`);
      const rows = page.locator(".workspace-node-list .workspace-object-row");
      await expect(rows).toHaveCount(20);
      const first = await rows.allTextContents();
      const next = await changed(page, () => page.getByRole("button", { name: "下一页", exact: true }).click());
      assert.ok(next.query.get("cursor"));
      assert.equal(next.body.total, 25);
      assert.equal(next.query.get("subscription_id"), source.id);
      assert.equal(next.query.get("protocol"), "http");
      assert.equal(next.body.items.length, 5);
      assert.ok(!(await rows.allTextContents()).some((text) => first.includes(text)));
      await page.getByRole("button", { name: "上一页", exact: true }).click();
      await expect(rows).toHaveCount(20);
      assert.deepEqual(await rows.allTextContents(), first);
      await page.getByRole("button", { name: "下一页", exact: true }).click();
      await expect(rows).toHaveCount(5);
      const filtered = await changed(page, () => page.getByLabel("搜索节点", { exact: true }).fill("Page 00"));
      assert.equal(filtered.body.total, 1);
      assert.equal(filtered.query.has("cursor"), false);
      assert.equal(filtered.query.get("offset"), "0");
      const [resized] = await Promise.all([
        page.waitForResponse((response) => {
          const url = new URL(response.url());
          return isNodes(response) && url.searchParams.get("limit") === "50" && url.searchParams.get("tag_keyword") === "Page 00";
        }),
        choose(page, "每页", "50 / 页"),
      ]);
      assert.equal(resized.status(), 200);
      // The filtered row count stays at one across the resize, so it cannot
      // prove that the router has committed the new page size before clearing.
      await expect.poll(() => new URL(page.url()).searchParams.get("size")).toBe("50");
      await expect(page.getByRole("combobox", { name: "每页", exact: true })).toContainText("50 / 页");
      await expect(rows).toHaveCount(1);
      const cleared = await changed(page, () => page.getByRole("button", { name: "清除全部", exact: true }).click());
      assert.equal(cleared.query.get("limit"), "50");
      assert.equal(cleared.body.total, 27);
      await expect(rows).toHaveCount(27);
      await expect(page).toHaveURL(origin + nodes + "?size=50");
    } finally {
      assert.ok((await context.request.delete(origin + `/api/v1/subscriptions/${source.id}`, { headers })).ok());
    }
  });
}
