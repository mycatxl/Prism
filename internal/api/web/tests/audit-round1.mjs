import assert from "node:assert/strict";
import { expect } from "@playwright/test";

async function csrfHeaders(context) {
  const cookie = (await context.cookies()).find((item) => item.name === "prism_csrf");
  assert.ok(cookie, "the isolated operator session must have CSRF protection");
  return { "X-Prism-CSRF": decodeURIComponent(cookie.value) };
}

async function keyFixture({ browser, context, origin }, name, run) {
  const headers = await csrfHeaders(context);
  let plan;
  let user;
  let tenant;
  try {
    const offer = await context.request.post(origin + "/api/v1/admin/plans", {
      headers, data: { name, duration_days: 30, max_keys: 2, price_micro: 1000000, is_hidden: true },
    });
    assert.equal(offer.status(), 201);
    plan = await offer.json();
    const account = await context.request.post(origin + "/api/v1/admin/users", {
      headers, data: { username: name.toLowerCase().replaceAll(" ", "-"), password: "synthetic-audit-password-only", role: "user", plan_id: plan.id, duration_days: 30 },
    });
    assert.equal(account.status(), 201);
    user = await account.json();
    tenant = await browser.newContext({ locale: "zh-CN", reducedMotion: "reduce" });
    await tenant.addInitScript(() => localStorage.setItem("prism.locale", "zh-CN"));
    await tenant.grantPermissions(["clipboard-read", "clipboard-write"], { origin });
    assert.equal((await tenant.request.post(origin + "/api/v1/auth/login", {
      data: { username: user.username, password: "synthetic-audit-password-only" },
    })).status(), 200);
    const page = await tenant.newPage();
    await page.goto(origin + "/ui/me/keys");
    await page.getByRole("button", { name: "创建密钥", exact: true }).first().click();
    const form = page.getByRole("dialog");
    await form.getByLabel("密钥名称 *", { exact: true }).fill(name);
    await run({ page, form, user, plan });
  } finally {
    if (tenant) await tenant.close();
    if (user) await context.request.delete(origin + "/api/v1/admin/users/" + user.id, { headers });
    if (plan) await context.request.delete(origin + "/api/v1/admin/plans/" + plan.id, { headers });
  }
}

export function registerRoundOneAuditChecks(check) {
  check("audit: quality deep links update a mounted Disclosure and preserve keyboard focus", async ({ page, origin }) => {
    await page.goto(origin + "/ui/ops/nodes");
    const trigger = page.getByRole("button", { name: /质量、能力与检测/ });
    await expect(trigger).toHaveAttribute("aria-expanded", "false");
    await page.evaluate(() => {
      history.pushState({}, "", "/ui/ops/nodes?purity_min=90");
      window.dispatchEvent(new PopStateEvent("popstate", { state: history.state }));
    });
    await expect(trigger).toHaveAttribute("aria-expanded", "true");
    const controls = await trigger.getAttribute("aria-controls");
    assert.ok(controls);
    const body = page.locator(`[id="${controls}"]`);
    await expect(body).toHaveAttribute("role", "region");
    await expect(body).toHaveAttribute("aria-labelledby", await trigger.getAttribute("id"));
    await expect(body).toBeVisible();
    await trigger.focus();
    await trigger.press("Enter");
    await expect(body).toBeHidden();
    await expect(trigger).toBeFocused();
    await trigger.press("Space");
    await expect(body).toBeVisible();
    await expect(trigger).toBeFocused();
  });

  check("audit: private renewals and public purchases keep pending confirmations and displayed prices", async (fixture) => {
    await keyFixture(fixture, "Audit payment client", async ({ page, form, user, plan }) => {
      const { context, origin } = fixture;
      const headers = await csrfHeaders(context);
      await form.getByRole("button", { name: "取消", exact: true }).click();
      assert.equal((await context.request.post(origin + "/api/v1/admin/users/" + user.id + "/balance", {
        headers, data: { delta_micro: 10000000, note: "Isolated audit balance" },
      })).status(), 200);

      const settlePending = async (pathname, submitName, expectedPrice) => {
        let release;
        const gate = new Promise((resolve) => { release = resolve; });
        let requested = 0;
        let requestedPrice;
        let complete;
        const completed = new Promise((resolve) => { complete = resolve; });
        const pattern = "**" + pathname;
        await page.route(pattern, async (route) => {
          if (route.request().method() !== "POST") return route.continue();
          requested++;
          requestedPrice = route.request().postDataJSON().expected_price_micro;
          await gate;
          try { await route.fulfill({ response: await route.fetch() }); } finally { complete(); }
        });
        try {
          const response = page.waitForResponse((reply) => new URL(reply.url()).pathname === pathname && reply.request().method() === "POST");
          const dialog = page.getByRole("dialog");
          await dialog.getByRole("button", { name: submitName, exact: true }).click();
          await expect.poll(() => requested).toBe(1);
          if (expectedPrice !== undefined) assert.equal(requestedPrice, expectedPrice);
          await expect(dialog.getByRole("button", { name: "取消", exact: true })).toBeDisabled();
          await expect(dialog.getByRole("button", { name: "关闭", exact: true })).toBeDisabled();
          await page.keyboard.press("Escape");
          await page.mouse.click(5, 5);
          await expect(dialog).toBeVisible();
          await expect(dialog.locator('button[aria-busy="true"]')).toBeDisabled();
          assert.equal(requested, 1);
          release();
          const settled = await response;
          assert.equal(settled.status(), 201);
          const result = await settled.json();
          assert.equal(result.replayed, false);
          await page.getByRole("dialog").getByRole("button", { name: "完成", exact: true }).click();
          await expect(page.getByRole("dialog")).toHaveCount(0);
          return result;
        } finally {
          release();
          if (requested) await completed;
          await page.unroute(pattern);
        }
      };

      await page.goto(origin + "/ui/me");
      await page.getByRole("button", { name: "续费当前套餐", exact: true }).click();
      const renewed = await settlePending("/api/v1/me/renewals", "确认续费");
      assert.equal(renewed.charged_micro, 1000000);
      assert.equal(renewed.balance_micro, 9000000);
      const automatic = page.getByRole("switch", { name: /^自动续费/ });
      await automatic.click();
      await expect(automatic).toHaveAttribute("aria-checked", "true");
      await automatic.click();
      await expect(automatic).toHaveAttribute("aria-checked", "false");

      assert.equal((await context.request.patch(origin + "/api/v1/admin/plans/" + plan.id, { headers, data: { is_hidden: false } })).status(), 200);
      await page.goto(origin + "/ui/me/plans");
      await page.locator(".pricing-card").filter({ hasText: plan.name }).getByRole("button", { name: "选择套餐", exact: true }).click();
      assert.equal((await context.request.patch(origin + "/api/v1/admin/plans/" + plan.id, { headers, data: { price_micro: 2000000 } })).status(), 200);
      const refused = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/me/purchases" && reply.request().method() === "POST");
      await page.getByRole("dialog").getByRole("button", { name: "确认购买", exact: true }).click();
      assert.equal((await refused).status(), 409, "a changed price must require another confirmation");
      const ownHeaders = await csrfHeaders(page.context());
      assert.equal((await (await page.context().request.get(origin + "/api/v1/me/balance", { headers: ownHeaders })).json()).balance_micro, 9000000);
      await page.getByRole("dialog").getByRole("button", { name: "取消", exact: true }).click();
      await page.getByRole("button", { name: "刷新", exact: true }).click();
      await expect(page.locator(".pricing-card").filter({ hasText: plan.name })).toContainText("2.000000");
      await page.locator(".pricing-card").filter({ hasText: plan.name }).getByRole("button", { name: "选择套餐", exact: true }).click();
      const bought = await settlePending("/api/v1/me/purchases", "确认购买", 2000000);
      assert.equal(bought.charged_micro, 2000000);
      assert.equal(bought.balance_micro, 7000000);
    });
  });

  check("audit: a stale plan editor preserves a concurrent hide and emergency stop", async ({ page, context, origin }) => {
    const headers = await csrfHeaders(context);
    let plan;
    try {
      const offer = await context.request.post(origin + "/api/v1/admin/plans", { headers, data: {
        name: "Audit stale catalogue editor", duration_days: 30, price_micro: 1000000,
      } });
      assert.equal(offer.status(), 201);
      plan = await offer.json();
      await page.goto(origin + "/ui/ops/plans");
      await page.locator(".workspace-object-row").filter({ hasText: plan.name }).click();
      await page.getByRole("dialog").getByRole("button", { name: "编辑", exact: true }).click();
      const dialog = page.getByRole("dialog");
      assert.equal((await context.request.patch(origin + "/api/v1/admin/plans/" + plan.id, { headers, data: { is_hidden: true, status: "disabled" } })).status(), 200);
      await dialog.getByLabel("套餐名称", { exact: true }).fill(plan.name + " renamed");
      const saved = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/admin/plans/" + plan.id && reply.request().method() === "PATCH");
      await dialog.getByRole("button", { name: "保存修改", exact: true }).click();
      const response = await saved;
      assert.equal(response.status(), 200);
      const stored = await response.json();
      assert.equal(stored.is_hidden, true);
      assert.equal(stored.status, "disabled");
      assert.equal(stored.name, plan.name + " renamed");
      await expect(page.getByRole("dialog")).toHaveCount(0);
    } finally {
      if (plan) await context.request.delete(origin + "/api/v1/admin/plans/" + plan.id, { headers });
    }
  });

  check("audit: fractional plan quotas can be edited without changing visibility or units", async ({ page, context, origin }) => {
    const headers = await csrfHeaders(context);
    let plan;
    try {
      const response = await context.request.post(origin + "/api/v1/admin/plans", { headers, data: {
        name: "Audit fractional private offer", traffic_bytes: 1610612736,
        max_bandwidth_bps: 1500000, duration_days: 30, price_micro: 2500001, is_hidden: true,
      } });
      assert.equal(response.status(), 201);
      plan = await response.json();
      await page.goto(origin + "/ui/ops/plans");
      await page.locator(".workspace-object-row").filter({ hasText: plan.name }).click();
      await page.getByRole("dialog").getByRole("button", { name: "编辑", exact: true }).click();
      const dialog = page.getByRole("dialog");
      for (const label of ["周期流量配额 (GB)", "最大带宽 (Mbps)"]) {
        assert.ok(await dialog.getByLabel(label, { exact: true }).evaluate((input) => input.checkValidity()), "stored fractional quotas must not make an unrelated edit invalid");
      }
      await dialog.getByLabel("套餐名称", { exact: true }).fill(plan.name + " renamed");
      const saved = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/admin/plans/" + plan.id && reply.request().method() === "PATCH");
      await dialog.getByRole("button", { name: "保存修改", exact: true }).click();
      const updated = await saved;
      assert.equal(updated.status(), 200);
      const stored = await updated.json();
      assert.equal(stored.traffic_bytes, 1610612736);
      assert.equal(stored.max_bandwidth_bps, 1500000);
      assert.equal(stored.price_micro, 2500001);
      assert.equal(stored.is_hidden, true);
      await expect(page.getByRole("dialog")).toHaveCount(0);
    } finally {
      if (plan) await context.request.delete(origin + "/api/v1/admin/plans/" + plan.id, { headers });
    }
  });

  check("audit: admin assignment requires an explicit active plan and valid duration", async ({ page, context, origin }) => {
    const headers = await csrfHeaders(context);
    let plan;
    let user;
    try {
      const offer = await context.request.post(origin + "/api/v1/admin/plans", { headers, data: {
        name: "Audit explicit private assignment", duration_days: 30, price_micro: 1000000, is_hidden: true,
      } });
      assert.equal(offer.status(), 201);
      plan = await offer.json();
      const account = await context.request.post(origin + "/api/v1/admin/users", { headers, data: {
        username: "audit-explicit-assignment", password: "synthetic-audit-password-only", role: "user",
      } });
      assert.equal(account.status(), 201);
      user = await account.json();
      await page.goto(origin + "/ui/ops/users/" + user.id);
      await page.getByRole("button", { name: "分配套餐", exact: true }).click();
      const dialog = page.getByRole("dialog");
      await expect(dialog.getByRole("combobox", { name: "选择套餐", exact: true })).toContainText("请选择套餐");
      await dialog.getByRole("button", { name: "确定", exact: true }).click();
      await expect(dialog.locator(".workspace-form-error")).toContainText("请选择套餐");
      await dialog.getByRole("combobox", { name: "选择套餐", exact: true }).click();
      await page.getByRole("option", { name: new RegExp(plan.name) }).click();
      await dialog.getByLabel("有效天数", { exact: true }).fill("");
      await dialog.getByRole("button", { name: "确定", exact: true }).click();
      await expect(dialog.locator(".workspace-form-error")).toContainText("有效天数");
      assert.equal((await (await context.request.get(origin + "/api/v1/admin/users/" + user.id)).json()).subscription, null, "invalid form input must not silently grant thirty days");
      await dialog.getByLabel("有效天数", { exact: true }).fill("30");
      const assigned = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/admin/subscriptions" && reply.request().method() === "POST");
      await dialog.getByRole("button", { name: "确定", exact: true }).click();
      assert.equal((await assigned).status(), 201);
      await expect(page.getByRole("dialog")).toHaveCount(0);
      const stored = await (await context.request.get(origin + "/api/v1/admin/users/" + user.id)).json();
      assert.equal(stored.subscription.plan_id, plan.id);
      await page.getByRole("button", { name: "暂停", exact: true }).click();
      await expect(page.getByRole("button", { name: "恢复", exact: true })).toBeVisible();
      assert.equal((await (await context.request.get(origin + "/api/v1/admin/users/" + user.id)).json()).subscription.status, "suspended");
	  assert.equal((await context.request.patch(origin + "/api/v1/admin/plans/" + plan.id, { headers, data: { status: "disabled" } })).status(), 200);
	  const [refusedResume] = await Promise.all([
	    page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/admin/subscriptions/" + stored.subscription.id && reply.request().method() === "PATCH"),
	    page.getByRole("button", { name: "恢复", exact: true }).click(),
	  ]);
	  assert.equal(refusedResume.status(), 409, "restoration must not bypass an emergency plan stop");
	  assert.equal((await (await context.request.get(origin + "/api/v1/admin/users/" + user.id)).json()).subscription.status, "suspended");
	  assert.equal((await context.request.patch(origin + "/api/v1/admin/plans/" + plan.id, { headers, data: { status: "active" } })).status(), 200);
      await page.getByRole("button", { name: "恢复", exact: true }).click();
      await expect(page.getByRole("button", { name: "暂停", exact: true })).toBeVisible();
      await page.getByRole("button", { name: "更换套餐", exact: true }).click();
      const replacement = page.getByRole("dialog");
      await replacement.getByRole("combobox", { name: "选择套餐", exact: true }).click();
      await page.getByRole("option", { name: new RegExp(plan.name) }).click();
      const replaced = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/admin/subscriptions" && reply.request().method() === "POST");
      await replacement.getByRole("button", { name: "确定", exact: true }).click();
      assert.equal((await replaced).status(), 201);
      await expect(page.getByRole("dialog")).toHaveCount(0);
      const renewedGrant = await (await context.request.get(origin + "/api/v1/admin/users/" + user.id)).json();
      assert.notEqual(renewedGrant.subscription.id, stored.subscription.id);
      assert.equal(renewedGrant.subscription.plan_id, plan.id);
    } finally {
      if (user) await context.request.delete(origin + "/api/v1/admin/users/" + user.id, { headers });
      if (plan) await context.request.delete(origin + "/api/v1/admin/plans/" + plan.id, { headers });
    }
  });

  check("audit: key expiry preserves the number entered in a browser number field", async (fixture) => {
    await keyFixture(fixture, "Audit expiry client", async ({ page, form }) => {
      await form.getByLabel("有效天数 (可选)", { exact: true }).fill("1e2");
      const issued = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/me/keys" && reply.request().method() === "POST");
      await form.getByRole("button", { name: "确认创建", exact: true }).click();
      const response = await issued;
      assert.equal(response.status(), 201);
      assert.equal(response.headers()["cache-control"], "no-store");
      const { key } = await response.json();
      assert.equal(Math.round((key.expires_at_ns - key.created_at_ns) / (86400 * 1e9)), 100, "1e2 days must be one hundred days rather than one day");
    });
  });

  check("audit: clipboard fallback copies the complete secret inside a modal and clears detached text", async (fixture) => {
    await keyFixture(fixture, "Audit clipboard client", async ({ page, form }) => {
      await form.getByRole("button", { name: "确认创建", exact: true }).click();
      const dialog = page.getByRole("dialog", { name: "密钥凭据已生成", exact: true });
      const credential = dialog.getByLabel("明文访问凭据", { exact: true });
      await expect(credential).toBeVisible();
      await page.evaluate(async () => {
        await navigator.clipboard.writeText("");
        window.auditRemovedCopyFields = [];
        window.auditCopyObserver = new MutationObserver((records) => {
          for (const record of records) for (const node of record.removedNodes) {
            if (node instanceof HTMLTextAreaElement && node.readOnly) window.auditRemovedCopyFields.push(node);
          }
        });
        window.auditCopyObserver.observe(document.body, { childList: true, subtree: true });
        Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
      });
      await dialog.getByRole("button", { name: "复制", exact: true }).click();
      await page.evaluate(() => { delete navigator.clipboard; });
      assert.ok(await credential.evaluate(async (input) => (await navigator.clipboard.readText()) === input.value), "fallback must copy the full credential despite the modal focus trap");
      assert.ok(await page.evaluate(() => window.auditRemovedCopyFields.length === 1 && window.auditRemovedCopyFields.every((node) => node.value === "")), "removed clipboard fields must not retain plaintext");
      await page.evaluate(async () => {
        window.auditCopyObserver.disconnect();
        delete window.auditCopyObserver;
        delete window.auditRemovedCopyFields;
        await navigator.clipboard.writeText("");
      });
      await dialog.getByRole("checkbox", { name: "我已将完整凭据保存到安全位置", exact: true }).check();
      const deliveredCredential = await credential.inputValue();
      await credential.evaluate((input) => { window.auditDeliveryInput = input; });
      await dialog.getByRole("button", { name: "我已保存，关闭", exact: true }).click();
      await expect(page.getByLabel("明文访问凭据", { exact: true })).toHaveCount(0);
      assert.ok(await page.evaluate(() => !window.auditDeliveryInput.isConnected && window.auditDeliveryInput.value === "" && !window.auditDeliveryInput.getAttribute("value")), "a removed delivery input must not retain the plaintext credential");
      assert.equal(await page.evaluate((secret) => {
        const values = [
          ...Array.from({ length: localStorage.length }, (_, index) => localStorage.getItem(localStorage.key(index)) ?? ""),
          ...Array.from({ length: sessionStorage.length }, (_, index) => sessionStorage.getItem(sessionStorage.key(index)) ?? ""),
          JSON.stringify(history.state) ?? "",
        ];
        return values.some((value) => value.includes(secret));
      }, deliveredCredential), false, "the one-time credential must not persist in browser storage or history state");
      await page.evaluate(() => { delete window.auditDeliveryInput; });
    });
  });

  check("audit: operator key delivery resets confirmation and clears secrets on user navigation", async ({ page, context, origin }) => {
    const headers = await csrfHeaders(context);
    let plan;
    const users = [];
    try {
      const offer = await context.request.post(origin + "/api/v1/admin/plans", { headers, data: {
        name: "Audit operator key delivery", duration_days: 30, max_keys: 2, price_micro: 1000000, is_hidden: true,
      } });
      assert.equal(offer.status(), 201);
      plan = await offer.json();
      for (const username of ["audit-key-owner-a", "audit-key-owner-b"]) {
        const account = await context.request.post(origin + "/api/v1/admin/users", { headers, data: {
          username, password: "synthetic-audit-password-only", role: "user", plan_id: plan.id, duration_days: 30,
        } });
        assert.equal(account.status(), 201);
        users.push(await account.json());
      }
      await page.goto(origin + "/ui/ops/users/" + users[0].id);
      for (let issuance = 0; issuance < 2; issuance++) {
        await page.getByRole("button", { name: "新建密钥", exact: true }).first().click();
        let dialog = page.getByRole("dialog");
        await dialog.getByLabel("密钥名称", { exact: true }).fill("Audit operator client " + issuance);
        await dialog.getByLabel("有效天数", { exact: true }).fill("1e2");
        const issued = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/v1/admin/users/" + users[0].id + "/keys" && reply.request().method() === "POST");
        await dialog.getByRole("button", { name: "生成密钥", exact: true }).click();
        const response = await issued;
        assert.equal(response.status(), 201);
        assert.equal(response.headers()["cache-control"], "no-store");
        const { key } = await response.json();
        assert.equal(Math.round((key.expires_at_ns - key.created_at_ns) / (86400 * 1e9)), 100);
        dialog = page.getByRole("dialog", { name: "密钥凭据已生成", exact: true });
        await expect(dialog.getByRole("button", { name: "我已保存，关闭", exact: true })).toBeDisabled();
        await page.keyboard.press("Escape");
        await page.mouse.click(5, 5);
        await expect(dialog).toBeVisible();
        if (issuance === 0) {
          await dialog.getByRole("checkbox", { name: "我已将完整凭据保存到安全位置", exact: true }).check();
          const adminCredential = await dialog.getByLabel("明文访问凭据", { exact: true }).inputValue();
          await dialog.getByLabel("明文访问凭据", { exact: true }).evaluate((input) => { window.auditAdminDeliveryInput = input; });
          await page.keyboard.press("Escape");
          await expect(page.getByLabel("明文访问凭据", { exact: true })).toHaveCount(0);
          assert.ok(await page.evaluate(() => !window.auditAdminDeliveryInput.isConnected && window.auditAdminDeliveryInput.value === "" && !window.auditAdminDeliveryInput.getAttribute("value")), "admin delivery must clear the detached credential input");
          assert.equal(await page.evaluate((secret) => [
            ...Array.from({ length: localStorage.length }, (_, index) => localStorage.getItem(localStorage.key(index)) ?? ""),
            ...Array.from({ length: sessionStorage.length }, (_, index) => sessionStorage.getItem(sessionStorage.key(index)) ?? ""),
            JSON.stringify(history.state) ?? "",
          ].some((value) => value.includes(secret)), adminCredential), false, "admin one-time credentials must not persist in browser storage or history state");
          await page.evaluate(() => { delete window.auditAdminDeliveryInput; });
        }
      }
      // Reuse the same React route, as browser navigation does; a reload would
      // hide a state-lifetime bug by rebuilding the entire application.
      await page.evaluate((path) => {
        history.pushState({}, "", path);
        window.dispatchEvent(new PopStateEvent("popstate", { state: history.state }));
      }, "/ui/ops/users/" + users[1].id);
      await expect(page.locator("main h1")).toHaveText(users[1].username);
      await expect(page.getByLabel("明文访问凭据", { exact: true })).toHaveCount(0);
      await page.evaluate((path) => {
        history.pushState({}, "", path);
        window.dispatchEvent(new PopStateEvent("popstate", { state: history.state }));
      }, "/ui/ops/users/" + users[0].id);
      await expect(page.locator("main h1")).toHaveText(users[0].username);
      await expect(page.getByLabel("明文访问凭据", { exact: true })).toHaveCount(0);
      const listed = await context.request.get(origin + "/api/v1/admin/users/" + users[0].id + "/keys");
      const listing = await listed.json();
      assert.equal(listing.items.length, 2);
      assert.ok(listing.items.every((key) => !("credential" in key) && !("secret" in key) && !("secret_hash" in key)), "key listings must expose metadata only");
    } finally {
      for (const user of users) await context.request.delete(origin + "/api/v1/admin/users/" + user.id, { headers });
      if (plan) await context.request.delete(origin + "/api/v1/admin/plans/" + plan.id, { headers });
    }
  });
}
