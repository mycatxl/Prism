import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { test } from "node:test";
import { build } from "esbuild";

const directory = await mkdtemp(join(tmpdir(), "prism-node-filters-"));
let filters;
try {
  const outfile = join(directory, "filters.mjs");
  await build({ entryPoints: [resolve(import.meta.dirname, "../src/features/nodes/filters.ts")], outfile, bundle: true, format: "esm", platform: "neutral", logLevel: "silent" });
  filters = await import(pathToFileURL(outfile).href);
} finally { await rm(directory, { recursive: true, force: true }); }

test("selecting an unlock service appends an independent available filter", () => {
  const selected = filters.updateNodeFilterParams(new URLSearchParams("check=netflix:available&check=gemini:blocked&platform_id=p1&page=4&cursor=old"), "capability", "chatgpt");
  assert.equal(selected.get("capability"), null);
  assert.deepEqual(selected.getAll("check"), ["netflix:available", "chatgpt:available"]);
  assert.equal(selected.get("platform_id"), "p1");
  assert.equal(selected.has("page"), false);
  assert.equal(selected.has("cursor"), false);
  const cleared = filters.updateNodeFilterParams(selected, "capability", "");
  assert.deepEqual(cleared.getAll("check"), []);
  assert.equal(cleared.get("platform_id"), "p1");
});

test("selecting a route platform preserves service access filters", () => {
  const selected = filters.updateNodeFilterParams(new URLSearchParams("check=chatgpt:available"), "platform_id", "p2");
  assert.equal(selected.get("platform_id"), "p2");
  assert.deepEqual(selected.getAll("check"), ["chatgpt:available"]);
});

test("a diagnostic outcome is removed when a filter chip is cleared", () => {
  const current = new URLSearchParams("check=chatgpt:blocked");
  const cleared = filters.updateNodeFilterParams(current, "check", "");
  assert.deepEqual(cleared.getAll("check"), []);
});

test("legacy diagnostic query links are dropped when rehydrated", () => {
  const legacy = filters.updateNodeFilterParams(new URLSearchParams("check=chatgpt:blocked"), "capability", "");
  assert.equal(legacy.has("capability"), false);
  assert.deepEqual(legacy.getAll("check"), []);
});

test("rehydrating a mixed legacy query preserves the positive service filter", () => {
  const mixed = filters.updateNodeFilterParams(new URLSearchParams("check=netflix:available"), "capability", "chatgpt");
  assert.deepEqual(mixed.getAll("check"), ["netflix:available", "chatgpt:available"]);
  assert.equal(mixed.has("capability"), false);
});
