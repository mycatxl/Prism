import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createRequire } from "node:module";
import test from "node:test";
import { build } from "esbuild";

// Compile the actual formatter and result component, then render that component
// with the same bundled React/ReactDOM copy in an offline server render.
const sourcePath = resolve(import.meta.dirname, "../src/features/jobs/JobsPage.tsx");
const directory = await mkdtemp(join(tmpdir(), "prism-job-unlocks-"));
let formatResult;
let JobResultDisclosure;
let ReactForTest;
let renderToStaticMarkup;
try {
  const outfile = join(directory, "job-results.cjs");
  const contents = `${await readFile(sourcePath, "utf8")}\nimport * as ReactForTest from "react";\nimport { renderToStaticMarkup } from "react-dom/server";\nexport { formatResult, ReactForTest, renderToStaticMarkup };\n`;
  await build({
    stdin: { contents, resolveDir: resolve(import.meta.dirname, "../src/features/jobs"), sourcefile: sourcePath, loader: "tsx" },
    outfile, bundle: true, platform: "node", format: "cjs", jsx: "automatic",
    define: { "import.meta.env": "{}" }, logLevel: "silent",
  });
  ({ formatResult, JobResultDisclosure, ReactForTest, renderToStaticMarkup } = createRequire(import.meta.url)(outfile));
} finally {
  await rm(directory, { recursive: true, force: true });
}

const translate = (key) => key === "可达服务" ? "Reachable services" : key;

test("job results expose exact available services and hide internal counters", () => {
  const raw = JSON.stringify({
    checks: { gemini: "available", claude: "blocked", google_captcha: "captcha", netflix: "region_limited", tiktok: "unknown", chatgpt: "error" },
    checks_stored: 6,
    checks_skipped: 1,
    offline_lookups: 2,
    reason: "CHECK_STORE_FAILED",
  });
  assert.deepEqual(formatResult(raw, translate), {
    services: ["Gemini"],
    details: ["reason=CHECK_STORE_FAILED"],
  });
});

test("job results omit empty checks and internal storage counters", () => {
  const raw = JSON.stringify({
    checks: { claude: "blocked", google_captcha: "captcha", netflix: "region_limited", tiktok: "unknown", chatgpt: "error" },
    checks_stored: 5,
    checks_skipped: 0,
    offline_lookups: 2,
  });
  assert.deepEqual(formatResult(raw, translate), { services: [], details: [] });
});

test("job results require an exact available outcome", () => {
  const raw = JSON.stringify({
    checks: { gemini: "available", uppercase: "AVAILABLE", padded: " available ", nested: { outcome: "available" }, missing: null, boolean: true },
    checks_stored: 6,
  });
  assert.deepEqual(formatResult(raw, translate), { services: ["Gemini"], details: [] });
});

test("job result summaries render services as a compact list without code formatting", () => {
  const summary = formatResult(JSON.stringify({ checks: { gemini: "available", chatgpt: "blocked" }, checks_stored: 2 }), translate);
  const markup = renderToStaticMarkup(ReactForTest.createElement(JobResultDisclosure, { summary, translate }));
  assert.match(markup, /<ul class="job-result-services" aria-label="Reachable services">/);
  assert.match(markup, /Gemini/);
  assert.doesNotMatch(markup, /<pre|检测结果/);
});

test("action diagnostics remain available beside the reachable-service list", () => {
  const summary = formatResult(JSON.stringify({ checks: { gemini: "available" }, reason: "CHECK_STORE_FAILED" }), translate);
  const markup = renderToStaticMarkup(ReactForTest.createElement(JobResultDisclosure, { summary, translate }));
  assert.match(markup, /<ul class="job-result-services"[^>]*><li>Gemini<\/li><\/ul>/);
  assert.match(markup, /reason=CHECK_STORE_FAILED/);
  assert.match(markup, /<pre class="workspace-code-block">reason=CHECK_STORE_FAILED<\/pre>/);
});

test("job details discard malformed check collections but keep actionable fields", () => {
  for (const checks of [null, "blocked", ["available", "blocked"], 6, true]) {
    assert.deepEqual(formatResult(JSON.stringify({ checks, checks_stored: 6, reason: "diagnostic" }), translate), {
      services: [], details: ["reason=diagnostic"],
    });
  }
});

test("malformed and non-check result JSON remains readable", () => {
  assert.deepEqual(formatResult('{"offline_lookups":2,"checks_stored":0,"reason":"CHECK_STORE_FAILED"}', translate), {
    services: [], details: ["reason=CHECK_STORE_FAILED"],
  });
  assert.deepEqual(formatResult("legacy raw result", translate), { services: [], details: ["legacy raw result"] });
});
