import assert from "node:assert/strict";
import { mkdir, mkdtemp, readFile, readdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createRequire } from "node:module";
import { chromium } from "@playwright/test";
import { build } from "esbuild";

const directory = await mkdtemp(join(tmpdir(), "prism-unlock-layout-"));
let jobsModule;
let renderCriteria;
let renderNodeIntel;
try {
  const jobsSourcePath = resolve(import.meta.dirname, "../src/features/jobs/JobsPage.tsx");
  const jobsSource = await readFile(jobsSourcePath, "utf8");
  const jobsOutfile = join(directory, "jobs-layout.cjs");
  await build({
    stdin: {
      contents: `${jobsSource}
import * as ReactForTest from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
export { formatResult, ReactForTest, renderToStaticMarkup };
export function renderJob(summary, translate) {
  const status = ReactForTest.createElement('span', { className: 'workspace-status workspace-status--signal' }, '已完成');
  const facts = ReactForTest.createElement('span', { className: 'workspace-object-row__facts' }, '尝试 1 · 2026-11-30');
  return renderToStaticMarkup(ReactForTest.createElement('section', { className: 'workspace-card' },
    ReactForTest.createElement('header', { className: 'workspace-card__head' }, ReactForTest.createElement('h2', { className: 'workspace-card__title' }, '节点结果')),
    ReactForTest.createElement('div', { className: 'workspace-card__body' },
      ReactForTest.createElement('div', { className: 'workspace-object-list' },
        ReactForTest.createElement('div', { className: 'workspace-object-row job-result-row' },
          ReactForTest.createElement('span', { className: 'workspace-object-row__leading' }, 'NODE'),
          ReactForTest.createElement('span', { className: 'workspace-object-row__identity' }, ReactForTest.createElement('strong', null, '0123456789abcdef0123456789abcdef'), ReactForTest.createElement('small', null, '第 5 步 解锁检测')),
          facts, ReactForTest.createElement('span', { className: 'workspace-object-row__status' }, status),
          ReactForTest.createElement('span', { className: 'workspace-object-row__action' }, ReactForTest.createElement(JobResultDisclosure, { summary, translate }))
        )
      )
    )
  ));
}
`,
      resolveDir: resolve(import.meta.dirname, "../src/features/jobs"),
      sourcefile: jobsSourcePath,
      loader: "tsx",
    },
    outfile: jobsOutfile,
    bundle: true,
    format: "cjs",
    platform: "node",
    jsx: "automatic",
    define: { "import.meta.env": "{}" },
    logLevel: "silent",
  });
  jobsModule = createRequire(import.meta.url)(jobsOutfile);

  const criteriaOutfile = join(directory, "platform-layout.cjs");
  await build({
    stdin: {
      contents: `
        import React from 'react';
        import { renderToStaticMarkup } from 'react-dom/server';
        import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
        import { useForm } from 'react-hook-form';
        import { NodeCriteriaFields } from './src/features/platforms/NodeCriteriaFields';
        import { defaultPlatformFormValues } from './src/features/platforms/formModel';
        function Criteria() {
          const form = useForm({ defaultValues: { ...defaultPlatformFormValues, required_checks_text: 'gemini:available\\nnetflix:available' } });
          return <NodeCriteriaFields form={form} idPrefix='visual-review' currentPolicy={undefined}/>;
        }
        export function renderCriteria() {
          const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
          client.setQueryData(['intel', 'checks'], [{ id: 'gemini', name: 'Gemini' }, { id: 'netflix', name: 'Netflix' }]);
          client.setQueryData(['platform-node-facets'], {
            total_nodes: 0, scanned: 0, truncated: false, regions: [], ip_types: [], purity_bands: [], protocols: [],
            quality_states: [], verdicts: [], confidences: [], countries: [], native_values: [], has_egress_ip: [],
            purity_states: [], latency_presets: [], checks: [], health_statuses: [], subscriptions: [],
          });
          const html = renderToStaticMarkup(<QueryClientProvider client={client}><section className='workspace-card'><header className='workspace-card__head'><h2 className='workspace-card__title'>编辑平台</h2></header><div className='workspace-card__body'><Criteria/></div></section></QueryClientProvider>);
          client.clear();
          return html;
        }
      `,
      resolveDir: resolve(import.meta.dirname, ".."),
      loader: "tsx",
    },
    outfile: criteriaOutfile,
    bundle: true,
    format: "cjs",
    platform: "node",
    jsx: "automatic",
    define: { "import.meta.env": "{}" },
    logLevel: "silent",
  });
  ({ renderCriteria } = createRequire(import.meta.url)(criteriaOutfile));

  const nodeIntelOutfile = join(directory, "node-intel-layout.cjs");
  await build({
    stdin: {
      contents: `
        import React from 'react';
        import { renderToStaticMarkup } from 'react-dom/server';
        import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
        import { NodeIntelPanel } from './src/features/nodes/NodeIntel';
        export function renderNodeIntel() {
          const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
          const intel = { state: 'valid', egress_ipv4: '203.0.113.7', egress_ipv6: '', colo: 'NRT', asn: 0, as_org: '', country: 'JP', city: 'Tokyo', ip_type: 'unknown', native: null, purity_score: null, purity_band: 'unknown', confidence: 'none', verdict: 'pending', flags: [], checks: { gemini: 'available', claude: 'blocked' }, assessed_at: '' };
          const panel = <QueryClientProvider client={client}><NodeIntelPanel intel={intel} nodeHash='fixture-node' ready={true} notify={()=>{}}/></QueryClientProvider>;
          const html = renderToStaticMarkup(<section className='workspace-card node-intel-visual'><header className='workspace-card__head'><h2 className='workspace-card__title'>节点情报</h2></header><div className='workspace-card__body'>{panel}</div></section>);
          client.clear();
          return html;
        }
      `,
      resolveDir: resolve(import.meta.dirname, ".."),
      loader: "tsx",
    },
    outfile: nodeIntelOutfile,
    bundle: true,
    format: "cjs",
    platform: "node",
    jsx: "automatic",
    define: { "import.meta.env": "{}" },
    logLevel: "silent",
  });
  ({ renderNodeIntel } = createRequire(import.meta.url)(nodeIntelOutfile));
} finally {
  await rm(directory, { recursive: true, force: true });
}

const dist = resolve(import.meta.dirname, "../dist");
const assets = await readdir(join(dist, "assets"));
const cssName = assets.find((name) => /^index-.*\.css$/.test(name));
assert.ok(cssName, "frozen production build must contain the current stylesheet");
const css = await readFile(join(dist, "assets", cssName), "utf8");
const translate = (key, values) => key === "Gemini" || key === "Netflix" ? key : values ? key.replace(/\{\{(\w+)\}\}/g, (_, name) => values[name]) : key;
const summary = jobsModule.formatResult(JSON.stringify({
  checks: { gemini: "available", netflix: "available", chatgpt: "blocked" },
  checks_stored: 3,
  reason: "CHECK_STORE_FAILED",
}), translate);
const jobs = jobsModule.renderJob(summary, translate);
const criteria = renderCriteria();
const nodeIntel = renderNodeIntel();
const html = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><style>${css}</style></head><body><main style="max-width:1200px;margin:auto;padding:24px"><div class="visual-grid">${jobs}${criteria}${nodeIntel}</div></main><style>.visual-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,440px),1fr));gap:16px}body{background:var(--p-canvas);color:var(--p-ink)}.workspace-card__head{display:flex;align-items:center;padding:14px 16px}.workspace-card__title{margin:0}</style></body></html>`;
const evidenceDir = process.env.PRISM_AUDIT_EVIDENCE_DIR || join(tmpdir(), "prism-unlock-audit-evidence");
await mkdir(evidenceDir, { recursive: true });

const browser = await chromium.launch({ headless: true });
try {
  const context = await browser.newContext({ offline: true, deviceScaleFactor: 1 });
  await context.route("**/*", (route) => route.abort());
  const page = await context.newPage();
  for (const width of [390, 1100, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await page.setContent(html, { waitUntil: "domcontentloaded" });
    const metrics = await page.evaluate(() => ({
      viewport: document.documentElement.clientWidth,
      scroll: document.documentElement.scrollWidth,
      jobServices: [...document.querySelectorAll(".job-result-services li")].map((node) => ({ text: node.textContent, rect: node.getBoundingClientRect().toJSON() })),
      details: document.querySelector(".job-result-summary .workspace-code-block")?.textContent ?? "",
      selectorItems: [...document.querySelectorAll(".workspace-unlock-requirement")].map((node) => ({ text: node.textContent, rect: node.getBoundingClientRect().toJSON() })),
      selectorError: document.querySelector(".workspace-form-error")?.textContent ?? "",
      nodeServices: [...document.querySelectorAll(".node-intel-visual ul[aria-label='可达服务'] li")].map((node) => ({ text: node.textContent, rect: node.getBoundingClientRect().toJSON() })),
      nodeLabels: document.querySelector(".node-intel-visual ul[aria-label='可达服务']")?.textContent ?? "",
    }));
    assert.equal(metrics.scroll, metrics.viewport, `horizontal overflow at ${width}px`);
    assert.deepEqual(metrics.jobServices.map((service) => service.text), ["Gemini", "Netflix"]);
    assert.match(metrics.details, /reason=CHECK_STORE_FAILED/);
    assert.equal(metrics.selectorItems.length, 2);
    assert.deepEqual(metrics.nodeServices.map((service) => service.text), ["Gemini"]);
    assert.doesNotMatch(metrics.nodeLabels, /可访问|claude/);
    assert.ok(metrics.jobServices.every((service) => service.rect.width > 0 && service.rect.height > 0));
    assert.ok(metrics.selectorItems.every((item) => item.rect.width > 0 && item.rect.height > 0));
    assert.ok(metrics.nodeServices.every((service) => service.rect.width > 0 && service.rect.height > 0));
    assert.equal(metrics.selectorError, "");
    await page.screenshot({ path: join(evidenceDir, `unlock-results-${width}.png`), fullPage: true });
  }
  await context.close();
} finally {
  await browser.close();
}

process.stdout.write(`Offline rendered Jobs, platform selector, and node Intel components at 390/1100/1440px; screenshots: ${evidenceDir}\n`);
