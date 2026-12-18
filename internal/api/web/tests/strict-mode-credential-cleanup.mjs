import assert from "node:assert/strict";
import { build } from "esbuild";

const bundle = build({
  stdin: {
    contents: `import React, { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { useClearCredentialInput } from "./src/hooks/useClearCredentialInput";
function Probe() {
  const [ref] = useClearCredentialInput("synthetic-credential-only");
  return React.createElement("input", { ref, value: "synthetic-credential-only", readOnly: true });
}
window.auditRoot = createRoot(document.getElementById("root"));
window.auditRoot.render(React.createElement(StrictMode, null, React.createElement(Probe)));`,
    resolveDir: new URL("..", import.meta.url).pathname,
    sourcefile: "strict-mode-credential-cleanup.ts",
    loader: "ts",
  },
  bundle: true,
  write: false,
  platform: "browser",
  format: "iife",
  define: { "process.env.NODE_ENV": '"development"' },
}).then((result) => result.outputFiles[0].text);

export function registerCredentialCleanupChecks(check) {
  check("audit: credential cleanup preserves the input through React StrictMode replay", async ({ page }) => {
    await page.setContent('<div id="root"></div>');
    await page.addScriptTag({ content: await bundle });
    const input = page.locator("#root input");
    await input.waitFor();
    assert.equal(await input.inputValue(), "synthetic-credential-only", "development effect replay must not erase the mounted credential");
    await page.evaluate(() => {
      window.auditDetachedInput = document.querySelector("#root input");
      window.auditRoot.unmount();
    });
    await page.waitForTimeout(0);
    assert.deepEqual(await page.evaluate(() => ({
      connected: window.auditDetachedInput.isConnected,
      value: window.auditDetachedInput.value,
      attribute: window.auditDetachedInput.getAttribute("value"),
    })), { connected: false, value: "", attribute: null }, "real unmount must clear the detached input and its attribute");
  });
}
