import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { test } from "node:test";
import { build } from "esbuild";

const directory = await mkdtemp(join(tmpdir(), "prism-unlock-labels-"));
let presentation;
let detail;
try {
  const outfile = join(directory, "check-presentation.mjs");
  await build({ entryPoints: [resolve(import.meta.dirname, "../src/features/intel/checkPresentation.ts")], outfile, bundle: true, format: "esm", platform: "neutral", logLevel: "silent" });
  presentation = await import(pathToFileURL(outfile).href);
  const apiFile = join(directory, "node-detail.mjs");
  await build({ entryPoints: [resolve(import.meta.dirname, "../src/features/nodes/detail/api.ts")], outfile: apiFile, bundle: true, format: "esm", platform: "neutral", define: { "import.meta.env": "{}" }, logLevel: "silent" });
  detail = await import(pathToFileURL(apiFile).href);
} finally { await rm(directory, { recursive: true, force: true }); }

test("only current access is presented as a service-availability result", () => {
  assert.equal(presentation.checkOutcomeLabel("gemini", "available"), "可访问");
  for (const outcome of ["blocked", "region_limited", "captcha", "error", "unknown", undefined]) assert.equal(presentation.checkOutcomeLabel("gemini", outcome), "");
  assert.deepEqual(presentation.checkOutcomeOptions(), [{ id: "available", label: "可访问" }]);
  assert.deepEqual(presentation.checkOutcomeOptions(), [{ id: "available", label: "可访问" }]);
});

test("detail API returns only unexpired available unlocks", () => {
  const now = Date.now() * 1_000_000;
  const rows = ["available", "blocked", "captcha", "unknown", "error"].map((outcome, index) => ({ check_id: `check-${index}`, outcome, valid_until_ns: now + 60_000_000_000 }));
  rows.push({ check_id: "expired", outcome: "available", valid_until_ns: now - 1 });
  const result = detail.normalizeIntelDetail({ node_hash: "node", checks: rows });
  assert.deepEqual(result.checks.map((row) => row.check_id), ["check-0"]);
});
