import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createRequire } from "node:module";
import test from "node:test";
import { build } from "esbuild";

const directory = await mkdtemp(join(tmpdir(), "prism-unlock-preview-"));
let renderPreview;
try {
  const outfile = join(directory, "preview.cjs");
  await build({
    stdin: { contents: `
      import React from 'react';
      import { renderToStaticMarkup } from 'react-dom/server';
      import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
      import { useForm } from 'react-hook-form';
      import { NodeCriteriaFields } from './src/features/platforms/NodeCriteriaFields';
      import { defaultPlatformFormValues } from './src/features/platforms/formModel';
      function Form({ values, currentPolicy }) {
        const form = useForm({ defaultValues: { ...defaultPlatformFormValues, ...values } });
        return <NodeCriteriaFields form={form} idPrefix='preview-test' currentPolicy={currentPolicy}/>;
      }
      export function renderPreview(values, currentPolicy) {
        const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
        client.setQueryData(['intel', 'checks'], [{ id: 'gemini', name: 'Gemini' }, { id: 'chatgpt', name: 'ChatGPT' }]);
        client.setQueryData(['platform-node-facets'], {
          total_nodes: 0, scanned: 0, truncated: false, regions: [], ip_types: [], purity_bands: [], protocols: [],
          quality_states: [], verdicts: [], confidences: [], countries: [], native_values: [], has_egress_ip: [],
          purity_states: [], latency_presets: [], checks: [], health_statuses: [], subscriptions: [],
        });
        const html = renderToStaticMarkup(<QueryClientProvider client={client}><Form values={values} currentPolicy={currentPolicy}/></QueryClientProvider>);
        const queries = client.getQueryCache().findAll({ queryKey: ['platform-scope-preview'] });
        return { client, query: queries[0], count: queries.length, html };
      }
    `, resolveDir: resolve(import.meta.dirname, ".."), loader: "tsx" },
    outfile, bundle: true, format: "cjs", platform: "node", jsx: "automatic",
    define: { "import.meta.env": "{}" }, logLevel: "silent",
  });
  ({ renderPreview } = createRequire(import.meta.url)(outfile));
} finally { await rm(directory, { recursive: true, force: true }); }

async function preview(values, currentPolicy) {
  const originalFetch = globalThis.fetch;
  const requests = [];
  globalThis.fetch = async (url, options) => {
    requests.push({ url, method: options.method, body: JSON.parse(options.body) });
    return Response.json({ matched: 0, scanned: 2, truncated: false, sample: [], excluded_by: {} });
  };
  const rendered = renderPreview(values, currentPolicy);
  try {
    assert.equal(rendered.count, 1, "the actual form must register exactly one preview query");
    await rendered.query.fetch();
    assert.equal(requests.length, 1);
    assert.equal(requests[0].url, "/api/v1/platforms/preview-scope");
    assert.equal(requests[0].method, "POST");
    return { body: requests[0].body, key: rendered.query.queryKey };
  } finally {
    rendered.client.clear();
    globalThis.fetch = originalFetch;
  }
}

test("the actual platform preview sends selected services as available admission requirements", async () => {
  const result = await preview({ required_checks_text: "gemini:blocked\nchatgpt:" });
  assert.deepEqual(result.body.quality_policy, { required_checks: { gemini: "available", chatgpt: "available" } });
  assert.equal("required_checks" in result.body.platform_spec, false, "use the backend's top-level quality_policy contract");
});

test("changing only a service requirement changes the actual preview cache key", async () => {
  const before = await preview({ required_checks_text: "" });
  const selected = await preview({ required_checks_text: "gemini:available" });
  const cleared = await preview({ required_checks_text: "" });
  assert.notDeepEqual(before.key, selected.key, "a cached unfiltered count must not stand in for the service-filtered preview");
  assert.deepEqual(before.key, cleared.key);
  assert.equal("quality_policy" in cleared.body, false);
});

test("editing service requirements keeps the same hidden policy gates in preview and save", async () => {
  const policy = { min_purity: 70, allowed_verdicts: ["favorable"], required_checks: { netflix: "available" } };
  const selected = await preview({ required_checks_text: "gemini:available" }, policy);
  assert.deepEqual(selected.body.quality_policy, { min_purity: 70, allowed_verdicts: ["favorable"], required_checks: { gemini: "available" } });
  const cleared = await preview({ required_checks_text: "" }, policy);
  assert.deepEqual(cleared.body.quality_policy, { min_purity: 70, allowed_verdicts: ["favorable"] });
  assert.notDeepEqual(selected.key, cleared.key);
  assert.deepEqual(policy.required_checks, { netflix: "available" });
});

test("the actual service selector uses hierarchy and service names without repeated status copy", () => {
  const { client, html } = renderPreview({ required_checks_text: "gemini:available" });
  try {
    assert.match(html, /服务可达要求/);
    assert.match(html, /<li class="workspace-unlock-requirement"><span title="gemini">Gemini<\/span>/);
    assert.match(html, /aria-label="移除服务 Gemini"/);
    assert.doesNotMatch(html, /Gemini \(gemini\)|Gemini：可访问|已选择 \d+ 项服务|请选择要求节点当前可访问的服务/);
    assert.doesNotMatch(html, /workspace-disclosure__meta|没有设定服务可达要求/);
  } finally {
    client.clear();
  }
});
