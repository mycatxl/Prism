import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { test } from "node:test";
import { build } from "esbuild";

const directory = await mkdtemp(join(tmpdir(), "prism-node-filters-"));
let filters;
let filterOptions;
try {
  const outfile = join(directory, "filters.mjs");
  await build({ entryPoints: [resolve(import.meta.dirname, "../src/features/nodes/filters.ts")], outfile, bundle: true, format: "esm", platform: "neutral", logLevel: "silent" });
  filters = await import(pathToFileURL(outfile).href);
  const optionsFile = join(directory, "filter-options.mjs");
  await build({ entryPoints: [resolve(import.meta.dirname, "../src/features/nodes/filterOptions.ts")], outfile: optionsFile, bundle: true, format: "esm", platform: "neutral", logLevel: "silent" });
  filterOptions = await import(pathToFileURL(optionsFile).href);
} finally {
  await rm(directory, { recursive: true, force: true });
}

test("latency shortcuts replace both range bounds and reset cursor paging", () => {
  const original = new URLSearchParams("latency_min=100&latency_max=500&page=4&cursor=old&protocol=vless&size=20&selected=node");
  const next = filters.updateNodeLatencyPreset(original, "excellent");
  assert.equal(next.get("latency_min"), null);
  assert.equal(next.get("latency_max"), "150");
  assert.equal(next.get("page"), null);
  assert.equal(next.get("cursor"), null);
  assert.equal(next.get("protocol"), "vless");
  assert.equal(next.get("size"), "20");
  assert.equal(next.get("selected"), "node");
  const cleared = filters.updateNodeLatencyPreset(next, "all");
  assert.equal(cleared.get("latency_max"), null);
});

test("egress status and exact address cannot leave contradictory filters", () => {
  const current = new URLSearchParams("has_egress_ip=false&egress_ip=[IP]");
  const address = filters.updateNodeFilterParams(current, "egress_ip", "  198.51.100.7  ");
  assert.equal(address.get("egress_ip"), "198.51.100.7");
  assert.equal(address.get("has_egress_ip"), "true");
  const noEgress = filters.updateNodeFilterParams(address, "has_egress_ip", "false");
  assert.equal(noEgress.get("has_egress_ip"), "false");
  assert.equal(noEgress.has("egress_ip"), false);
});

test("health presets clear legacy aliases and custom boolean filters are preserved", () => {
  const current = new URLSearchParams("enabled=false&has_outbound=false&circuit_open=true&tag_keyword=needle");
  const healthy = filters.updateNodeFilterParams(current, "status", "healthy");
  assert.equal(healthy.get("status"), "healthy");
  assert.equal(healthy.has("enabled"), false);
  assert.equal(healthy.has("has_outbound"), false);
  assert.equal(healthy.has("circuit_open"), false);
  assert.equal(filters.nodeHealthMode(healthy), "healthy");
  const custom = filters.updateNodeFilterParams(new URLSearchParams("status=error"), "circuit_open", "true");
  assert.equal(custom.has("status"), false);
  assert.equal(custom.get("circuit_open"), "true");
  assert.equal(filters.nodeHealthMode(custom), "custom");
});

test("removing one condition preserves the remaining source and region constraints", () => {
  const source = new URLSearchParams("platform_id=p1&subscription_id=s1&region=jp&country=JP");
  const cleared = filters.updateNodeFilterParams(source, "region", "");
  assert.equal(cleared.has("region"), false);
  assert.equal(cleared.get("country"), "JP");
  assert.equal(cleared.get("platform_id"), "p1");
  assert.equal(cleared.get("subscription_id"), "s1");
  assert.equal(source.get("region"), "jp");
});

test("invalid latency ranges and region codes block the query instead of widening it", () => {
  for (const draft of [{ status: "invalid" }, { purity_min: " " }, { purity_min: "0x10" }, { purity_min: "1.00000000000000001" }, { asn: "0x10" }, { latency_max: "0x10" }, { latency_max: "NaN" }, { latency_min: "-1" }, { latency_max: "3600001" }, { latency_min: "300", latency_max: "150" }, { latency_min: "150", latency_max: "150" }, { region: "Japan" }, { has_egress_ip: "maybe" }, { has_egress_ip: "false", egress_ip: "[IP]" }]) {
    assert.ok(filters.nodeFilterError(draft), JSON.stringify(draft));
  }
  assert.equal(filters.nodeFilterError({ latency_min: "100.5", latency_max: "300", region: "JP" }), "");
});

test("node unlock query normalization accepts only available outcomes", () => {
  assert.deepEqual(filters.nodeAvailableCheckFilters(new URLSearchParams("check=chatgpt:blocked")), []);
  assert.deepEqual(filters.nodeAvailableCheckFilters(new URLSearchParams("check=Gemini:AVAILABLE")), ["gemini:available"]);
  assert.deepEqual(filters.nodeAvailableCheckFilters(new URLSearchParams("check=chatgpt")), []);
});

test("unsupported or malformed check query values block the node query instead of widening it", () => {
  for (const query of ["check=chatgpt:blocked", "check=chatgpt", "check=bad.id:available", "capability=bad.id"]) {
    assert.ok(filters.nodeCheckFilterError(new URLSearchParams(query)), query);
  }
  assert.equal(filters.nodeCheckFilterError(new URLSearchParams("check=Gemini:AVAILABLE")), "");
  assert.equal(filters.nodeCheckFilterError(new URLSearchParams("capability=chatgpt")), "");
});

test("selecting an unlock capability applies only the available outcome filter", () => {
  const selected = filters.updateNodeFilterParams(new URLSearchParams("check=netflix:blocked&page=4&cursor=old"), "capability", "chatgpt");
  assert.equal(selected.get("capability"), null);
  assert.deepEqual(selected.getAll("check"), ["chatgpt:available"]);
  assert.equal(selected.has("page"), false);
  assert.equal(selected.has("cursor"), false);
  const cleared = filters.updateNodeFilterParams(selected, "capability", "");
  assert.equal(cleared.has("capability"), false);
  assert.deepEqual(cleared.getAll("check"), []);
});

test("clearing one visible unlock chip preserves the other selected services", () => {
  const current = new URLSearchParams("check=gemini:available&check=netflix:available&platform_id=p1&page=3&cursor=old&region=jp");
  const cleared = filters.removeNodeAvailableCheckFilter(current, "gemini");
  assert.deepEqual(cleared.getAll("check"), ["netflix:available"]);
  assert.equal(cleared.get("platform_id"), "p1");
  assert.equal(cleared.has("page"), false);
  assert.equal(cleared.has("cursor"), false);
  assert.equal(cleared.get("region"), "jp");
});

test("intel country selections normalize to the API's uppercase ISO code", () => {
  const current = new URLSearchParams("region=jp&country=us");
  const next = filters.updateNodeFilterParams(current, "country", "jp");
  assert.equal(next.get("country"), "JP");
  assert.equal(next.get("region"), "jp");
  assert.equal(current.get("country"), "us");
  assert.equal(filters.updateNodeFilterParams(next, "country", "").has("country"), false);
});

test("protocol aliases and quality enums have readable node filter labels", () => {
  assert.equal(filterOptions.nodeProtocolLabel("ss"), "Shadowsocks");
  assert.equal(filterOptions.nodeProtocolLabel("direct", (key) => key === "直连" ? "Direct connection" : key), "Direct connection");
  assert.equal(filterOptions.nodeFilterValueLabel("quality_state", "partial", (key) => key === "评估部分完成" ? "Assessment partially complete" : key), "Assessment partially complete");
  assert.equal(filterOptions.nodeProtocolLabel("ssr"), "ShadowsocksR");
  assert.equal(filterOptions.nodeProtocolLabel("socks5"), "SOCKS5");
  assert.equal(filterOptions.nodeFilterValueLabel("quality_state", "partial", (key) => key === "评估部分完成" ? "Assessment partially complete" : key), "Assessment partially complete");
  assert.equal(filterOptions.nodeFilterValueLabel("ip_type", "datacenter"), "数据中心");
});
