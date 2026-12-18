import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const deposit = readFileSync(new URL("../src/features/me/DepositPage.tsx", import.meta.url), "utf8");
const settings = readFileSync(new URL("../src/features/systemConfig/SystemConfigPage.tsx", import.meta.url), "utf8");
const translations = readFileSync(new URL("../src/i18n/translations.ts", import.meta.url), "utf8");

test("TRX deposit quote gates creation and displays locked USDT balance", () => {
  assert.match(deposit, /const trxQuoteUsable = currency !== "trx" \|\| \(conversionRate > 0 && rateExpiresAtNs > nowNs\)/);
  assert.match(deposit, /if \(!trxQuoteUsable\) return \{ state: "credit" \}/);
  assert.match(deposit, /value=\{`\$\{formatMicro\(intent\.credit_micro \?\? intent\.amount_micro\)\} USDT`\}/);
  assert.match(deposit, /hint=\{`\$\{t\("最小"\)\} \$\{formatMicro\(minMicro\)\} \$\{unit\}`\}/);
  assert.match(deposit, /t\(trxFixedRate \? "固定报价" : "市场报价"\)/);
  assert.match(deposit, /label=\{t\("到账余额单位"\)\} value="USDT"/);
  assert.match(settings, /tron_trx_rate_source: "market" \| "fixed"/);
  assert.match(settings, /"TRX 行情报价自动更新；此固定值仅用于固定报价模式。"/);
  assert.match(translations, /"到账余额单位"/);
  assert.match(translations, /"TRX 行情报价自动更新；此固定值仅用于固定报价模式。"/);
  assert.match(translations, /"已过期，请刷新"/);
  assert.match(translations, /"选择服务后，节点必须可以访问该服务。"/);
});

test("rate source round-trips through the runtime settings editor", () => {
  const api = readFileSync(new URL("../src/features/systemConfig/api.ts", import.meta.url), "utf8");
  const types = readFileSync(new URL("../src/features/systemConfig/types.ts", import.meta.url), "utf8");
  assert.match(api, /tron_trx_rate_source: "market"/);
  assert.match(api, /tron_trx_rate_source: raw\.tron_trx_rate_source === "fixed" \? "fixed" : "market"/);
  assert.match(types, /tron_trx_rate_source: "market" \| "fixed"/);
  assert.match(settings, /tron_trx_rate_source: "market" \| "fixed"/);
  assert.match(settings, /tron_trx_rate_source: config\.tron_trx_rate_source/);
  assert.match(settings, /tron_trx_rate_source: form\.tron_trx_rate_source/);
  assert.match(settings, /ControlTabs[\s\S]*id:\s*"market"[\s\S]*id:\s*"fixed"/);
});
