import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { test } from "node:test";
import { build } from "esbuild";

const directory = await mkdtemp(join(tmpdir(), "prism-node-api-query-"));
let api;
try {
  const outfile = join(directory, "nodes.mjs");
  await build({ entryPoints: [resolve(import.meta.dirname, "../src/features/nodes/api.ts")], outfile, bundle: true, format: "esm", platform: "neutral", define: { "import.meta.env": "{}" }, logLevel: "silent" });
  api = await import(pathToFileURL(outfile).href);
} finally { await rm(directory, { recursive: true, force: true }); }

test("node query sends only available unlock outcomes", () => {
  const query = api.buildNodeListQuery({ limit: 50, capability: "gemini", check: ["gemini:available", "chatgpt:available", "netflix:blocked", "oops"] });
  assert.equal(query.get("capability"), null);
  assert.deepEqual(query.getAll("check"), ["gemini:available", "chatgpt:available"]);
  const legacyAlias = api.buildNodeListQuery({ capability: "gemini" });
  assert.deepEqual(legacyAlias.getAll("check"), ["gemini:available"]);
  const upper = api.buildNodeListQuery({ check: ["Gemini:AVAILABLE"] });
  assert.deepEqual(upper.getAll("check"), ["gemini:available"]);
  const noUnlock = api.buildNodeListQuery({ check: ["gemini:blocked"] });
  assert.deepEqual(noUnlock.getAll("check"), []);
});
