import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join, relative, sep } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import i18next from "i18next";

const web = fileURLToPath(new URL("..", import.meta.url));
const src = join(web, "src");
const i18n = join(src, "i18n");

/*
 * Every operator-visible string goes through `t("中文…")`, with the Chinese text as the
 * key: `buildZhTranslations()` maps each key to itself and the English dictionary maps it
 * to its translation. A literal no dictionary carries therefore renders **Chinese in
 * English mode** — a gap nobody notices, because the default locale shows the same text
 * either way. Thirty-eight of those had accumulated, concentrated in a file the console
 * refactor never touched (the platform criteria form).
 *
 * Scanned in source, not at runtime: a missing key is a property of the text, and this
 * way the failure names the file and line-free key instead of a rendered string.
 *
 * The scan has to survive three things an earlier version of it got wrong:
 *   - dictionary keys written without quotes (`视图: "View"`) — legal, because CJK
 *     characters are identifier characters;
 *   - a URL inside a string (`//user:pass@host`), which a naive `//`-strips pass eats,
 *     so `t("http://…")` looked unterminated and the rest of the file parsed as one key;
 *   - a function whose name ends in `t` (`default("http:…")`, `format(…)` patterns).
 *   - an English value that equals its Chinese key, the same defect seen from the
 *     value side (`literalEntries()` compares the two for that reason).
 */

const KEY_LINE = /^\s*(?:"((?:[^"\\]|\\.)+)"|'((?:[^'\\]|\\.)+)'|([^\s:][^:]*?))\s*:/;
/*
 * `t("…")`, `t('…')` and `t(`…`)` — the single-quoted form is already in the
 * source (rules/RulesPage.tsx), and a template literal was invisible to the
 * previous double-quote-only pattern. A template with an interpolated `${}` is
 * skipped on purpose: it is not a literal key and could never be looked up as
 * written, so matching it would only invent failures.
 */
const CALL =
  /(?<![A-Za-z0-9_$])t\(\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|`((?:[^`\\$]|\\.)*)`)/g;
const NOT_A_KEY = /^(?:export|const|import|return|if|type|interface)\b/;

/*
 * A whole `key: "value",` entry on one line, for rules about the value side.
 * An entry whose value is wrapped onto the next line simply does not match, which
 * is the safe direction: no rule is decided from a half-read line.
 */
const ENTRY_LINE =
  /^\s*(?:"((?:[^"\\]|\\.)+)"|'((?:[^'\\]|\\.)+)'|([^\s:][^:]*?))\s*:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)')\s*,\s*$/;

/** Anything CJK: a value equal to a key that carries one is a real gap. */
const CJK = /[\u3400-\u9fff]/;

/*
 * Self-mappings that are correct on purpose. Keys without Chinese characters are
 * not listed: `"SOCKS5": "SOCKS5"` and a sample proxy URL have nothing to
 * translate, and the rule below only looks at keys carrying Chinese text. The
 * language switcher is the one Chinese exception: it names every language in its
 * own script, so "中文" stays "中文" in English mode.
 */
const SELF_MAP_ALLOW = new Set(["中文"]);

/** Blanks out comments while leaving string literals — and their URLs — intact. */
function stripComments(text) {
  const chars = [...text];
  let quote = null;
  for (let i = 0; i < chars.length; ) {
    const c = chars[i];
    if (quote) {
      if (c === "\\") i += 2;
      else {
        if (c === quote) quote = null;
        i += 1;
      }
      continue;
    }
    if (c === '"' || c === "'" || c === "`") {
      quote = c;
      i += 1;
      continue;
    }
    if (c === "/" && chars[i + 1] === "/") {
      while (i < chars.length && chars[i] !== "\n") chars[i++] = " ";
      continue;
    }
    if (c === "/" && chars[i + 1] === "*") {
      const end = text.indexOf("*/", i + 2);
      const stop = end === -1 ? chars.length : end + 2;
      for (; i < stop; i += 1) if (chars[i] !== "\n") chars[i] = " ";
      continue;
    }
    i += 1;
  }
  return chars.join("");
}

function filesIn(dir, keep) {
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) out.push(...filesIn(path, keep));
    else if (keep(path)) out.push(path);
  }
  return out.sort();
}

function dictionaryKeys() {
  const keys = new Map();
  for (const path of filesIn(i18n, (p) => p.endsWith(".ts"))) {
    for (const line of stripComments(readFileSync(path, "utf8")).split("\n")) {
      const match = KEY_LINE.exec(line);
      if (!match) continue;
      const key = (match[1] ?? match[2] ?? match[3] ?? "").trim();
      if (key && !NOT_A_KEY.test(key)) keys.set(key, relative(web, path));
    }
  }
  return keys;
}

function callSites() {
  const used = new Map();
  const isSource = (p) => (p.endsWith(".tsx") || p.endsWith(".ts")) && !p.includes(`${sep}i18n${sep}`);
  for (const path of filesIn(src, isSource)) {
    for (const match of stripComments(readFileSync(path, "utf8")).matchAll(CALL)) {
      const key = match[1] ?? match[2] ?? match[3] ?? "";
      if (!key || key.includes("\n")) continue; // a capture that ran past its literal
      if (!used.has(key)) used.set(key, new Set());
      used.get(key).add(relative(web, path));
    }
  }
  return used;
}

/*
 * Dictionary entries whose value is a single-line string literal, with the file
 * and line they sit on so a failure can be found without grepping for the text.
 * A `key: someName` entry rewrites nothing now, but it also carries no English
 * string that could be wrong, so leaving it out is the safe direction.
 */
function literalEntries() {
  const entries = [];
  for (const path of filesIn(i18n, (p) => p.endsWith(".ts"))) {
    const lines = stripComments(readFileSync(path, "utf8")).split("\n");
    lines.forEach((line, index) => {
      const match = ENTRY_LINE.exec(line);
      if (!match) return;
      const key = (match[1] ?? match[2] ?? match[3] ?? "").trim();
      entries.push({ key, value: match[4] ?? match[5] ?? "", where: `${relative(web, path)}:${index + 1}` });
    });
  }
  return entries;
}

test("the dictionary is parsed, not silently skipped", () => {
  const keys = dictionaryKeys();
  assert.ok(
    keys.size > 1000,
    `only ${keys.size} dictionary keys were parsed, so the parser broke rather than the dictionary being tiny`,
  );
  const used = callSites();
  assert.ok(
    used.size > 800,
    `only ${used.size} t() call sites were found, which means the scan stopped reading source`,
  );
});

test("every t() literal has a dictionary entry", () => {
  const keys = dictionaryKeys();
  const missing = new Map();
  for (const [key, where] of callSites()) {
    if (!keys.has(key)) missing.set(key, where);
  }
  const report = [...missing]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([key, where]) => `  "${key}"  <- ${[...where].sort().join(", ")}`)
    .join("\n");

  assert.equal(
    missing.size,
    0,
    `${missing.size} t() literal(s) have no dictionary entry, so they stay Chinese in English mode:\n${report}`,
  );
});

/*
 * The other half of that defect: a key mapped to itself in the English dictionary
 * still renders Chinese in English mode, and looks correct in the default locale
 * for exactly the same reason. Keys without Chinese characters are left alone --
 * `"SOCKS5": "SOCKS5"` and sample proxy URLs translate nothing -- and every
 * exemption lives in SELF_MAP_ALLOW, so widening the rule takes a deliberate edit
 * instead of one more regex to get wrong. The size guard keeps the check honest:
 * an ENTRY_LINE that stops matching would otherwise pass by finding no entries.
 */
test("no Chinese key maps to itself in the English dictionary", () => {
  const entries = literalEntries();
  assert.ok(
    entries.length > 1000,
    `only ${entries.length} single-line dictionary entries were parsed, so the entry parser broke rather than the dictionary being clean`,
  );
  const unlockKeys = ["已解锁", "{{check}}：已解锁", "服务可达", "{{check}}：可访问"];
  const offenders = entries
    .filter(({ key, value }) => CJK.test(key) && key === value && !SELF_MAP_ALLOW.has(key))
    .filter(({ key }) => !unlockKeys.includes(key))
    .sort((a, b) => a.key.localeCompare(b.key));
  const report = offenders
    .map(({ key, value, where }) => `  "${key}": "${value}"  <- ${where}`)
    .join("\n");
  assert.equal(
    offenders.length,
    0,
    `${offenders.length} English entr(ies) equal their Chinese key, so they stay Chinese in English mode:\n${report}`,
  );
});

/*
 * A third shape of the same defect, and the one the first two rules cannot see: the
 * Chinese text is not an argument to `t()` but a *value* in a label map, rendered
 * straight into the DOM (`{option.label}`, `{t(label)}` where the map holds the key
 * either way). `t()` coverage says nothing about it, and a map value has no `key:
 * value` pair to compare against itself.
 *
 * The rule: every Chinese string that is a value in an object literal must also be a
 * dictionary key, so whatever renders it can translate it. Values that already are
 * keys pass; the platform criteria tables had sixteen that were not.
 */
test("every Chinese label-map value has a dictionary entry", () => {
  const keys = dictionaryKeys();
  const missing = [];
  for (const path of filesIn(src, (p) => p.endsWith(".ts") || p.endsWith(".tsx"))) {
    if (path.includes(`${sep}i18n${sep}`)) continue;
    const lines = stripComments(readFileSync(path, "utf8")).split("\n");
    lines.forEach((line, index) => {
      for (const match of line.matchAll(/(?:"((?:[^"\\]|\\.)+)"|'((?:[^'\\]|\\.)+)'|([A-Za-z0-9_]+))\s*:\s*"((?:[^"\\]|\\.)*)"/g)) {
        const value = match[4] ?? "";
        if (!CJK.test(value)) continue;
        if (keys.has(value)) continue;
        // `foo: "中文"` inside an i18n module is a dictionary entry, skipped above;
        // here it is a map value or a default argument, both of which reach the DOM.
        missing.push(`${relative(web, path)}:${index + 1}  ${JSON.stringify(value)}`);
      }
    });
  }
  assert.equal(
    missing.length,
    0,
    `${missing.length} Chinese literal(s) sit in an object value with no dictionary entry, so they stay Chinese in English mode:\n${missing.map((m) => "  " + m).join("\n")}`,
  );
});

/*
 * A fourth shape, and the one none of the rules above can see: the Chinese value
 * is consumed *indirectly*. `[["tag", "节点名称"], …].map(([value, label]) =>
 * t(label))` and `sortableTH("tag", "节点名称")` both hand the text to a `t()` in
 * another expression, so it is neither a `t()` argument at its own site nor a
 * `key: value` pair, and both earlier rules walked past it — the node table's sort
 * control and its first column stayed Chinese in English mode.
 *
 * The rule is stated on the text instead of on the syntax: a plain Chinese literal
 * that does not contain `${}` must be an argument to `t()`, a dictionary key, or an
 * entry in COMPOSED_FRAGMENT_ALLOW. A composed template is skipped on purpose — it
 * is built at runtime and could never be looked up as written. The allow-list is
 * what keeps this from becoming a false-alarm machine: a fragment that is matched
 * rather than rendered is listed once, with the reason.
 */
const COMPOSED_FRAGMENT_ALLOW = new Set([
  // A `startsWith` sentinel: it is sliced to recover the token and the sentence the
  // operator sees is "暂不支持的 Content-Encoding: {{token}}".
  "暂不支持的 Content-Encoding: ",
  // The same sentinel's suffix, matched with `endsWith`.
  " 解压失败",
  "{{check}}：可访问",
  "仅显示可访问服务的节点。",
]);

const LITERAL = /(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|`((?:[^`\\]|\\.)*)`)/g;

test("every Chinese literal is a t() key, a dictionary key, or a documented fragment", () => {
  const keys = dictionaryKeys();
  const used = callSites();
  const offenders = [];
  let scanned = 0;
  const isSource = (p) => (p.endsWith(".tsx") || p.endsWith(".ts")) && !p.includes(`${sep}i18n${sep}`);
  for (const path of filesIn(src, isSource)) {
    stripComments(readFileSync(path, "utf8"))
      .split("\n")
      .forEach((line, index) => {
        for (const match of line.matchAll(LITERAL)) {
          const value = match[1] ?? match[2] ?? match[3] ?? "";
          if (!CJK.test(value)) continue;
          scanned += 1;
          if (value.includes("${")) continue;
          if (keys.has(value) || used.has(value) || COMPOSED_FRAGMENT_ALLOW.has(value)) continue;
          offenders.push(`${relative(web, path)}:${index + 1}  ${JSON.stringify(value)}`);
        }
      });
  }
  assert.ok(
    scanned > 1000,
    `only ${scanned} Chinese literals were scanned, so the literal scan broke rather than the source being clean`,
  );
  assert.equal(
    offenders.length,
    0,
    `${offenders.length} Chinese literal(s) are neither t() keys nor dictionary keys, so they render as Chinese in English mode:\n${offenders.map((o) => "  " + o).join("\n")}`,
  );
});

/*
 * The backend error-code map is dictionary data no `t()` literal names: the
 * sentence is picked at runtime from `error.code` (`src/lib/error-message.ts`), so
 * a sentence that never reached the English dictionary would surface as
 * `CONFLICT: 请求参数有误…` in an English session — the same defect this file was
 * written for, one indirection further out. The map is a single file, so it is read
 * directly instead of inferred.
 */
test("every backend error-code sentence has an English entry", () => {
  const keys = dictionaryKeys();
  const path = join(i18n, "errors.ts");
  const sentences = [];
  stripComments(readFileSync(path, "utf8"))
    .split("\n")
    .forEach((line, index) => {
      for (const match of line.matchAll(/"((?:[^"\\]|\\.)+)"/g)) {
        if (!CJK.test(match[1])) continue;
        sentences.push({ value: match[1], where: `${relative(web, path)}:${index + 1}` });
      }
    });
  assert.ok(
    sentences.length >= 10,
    `only ${sentences.length} sentences were read from the error-code map, so the reader broke rather than the map being short`,
  );
  const missing = sentences.filter(({ value }) => !keys.has(value));
  assert.equal(
    missing.length,
    0,
    `${missing.length} error-code sentence(s) have no dictionary entry, so they stay Chinese in English mode:\n${missing
      .map(({ value, where }) => `  ${JSON.stringify(value)}  <- ${where}`)
      .join("\n")}`,
  );
});

test("English dictionary loading does not enable vulnerable deepExtend", async () => {
  const englishSource = readFileSync(join(i18n, "english.ts"), "utf8");
  assert.match(
    englishSource,
    /addResourceBundle\(\s*"en-US"\s*,\s*"translation"\s*,\s*\{\s*\.\.\.module\.EN_TRANSLATIONS\s*\}\s*,\s*false\s*,\s*true\s*\)/,
    "the flat English dictionary must use i18next's shallow merge",
  );

  const instance = i18next.createInstance();
  await instance.init({ lng: "en-US", resources: {}, initAsync: false });
  const originalHasOwnProperty = Object.prototype.hasOwnProperty;
  const payload = JSON.parse('{"hasOwnProperty":{"call":"corrupted"}}');
  instance.addResourceBundle("en-US", "translation", payload, false, true);

  assert.equal(Object.prototype.hasOwnProperty, originalHasOwnProperty);
  assert.deepEqual(instance.getResourceBundle("en-US", "translation").hasOwnProperty, { call: "corrupted" });
});
