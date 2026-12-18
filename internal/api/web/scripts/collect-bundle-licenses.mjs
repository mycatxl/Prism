import { createHash } from "node:crypto";
import { mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { basename, dirname, extname, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const scriptDir = dirname(fileURLToPath(import.meta.url));
const root = resolve(scriptDir, "..");
const nodeModules = resolve(root, "node_modules");
const outputRoot = resolve(process.env.PRISM_LICENSE_OUTPUT_DIR || "");
if (!process.env.PRISM_LICENSE_OUTPUT_DIR) throw new Error("PRISM_LICENSE_OUTPUT_DIR is required");
process.env.PRISM_ISOLATED_WEB_BUILD = "1";
const exceptions = new Map([
  ["react-remove-scroll-bar@2.3.8", resolve(root, "LICENSES/react-remove-scroll-bar-2.3.8-MIT.txt")],
]);
const legalFile = /^(license|licence|copying|notice|copyright)(?:[._-].*)?$/i;

function isLegalFile(name) {
  const extension = extname(name).toLowerCase();
  const stem = extension ? name.slice(0, -extension.length) : name;
  return legalFile.test(stem) && (!extension || [".txt", ".md", ".rst", ".html", ".htm"].includes(extension));
}

function packageForModule(id) {
  const matches = [...id.matchAll(/(?:^|[\\/])node_modules[\\/]((?:@[^\\/]+[\\/])?[^\\/]+)/g)];
  const packagePath = matches.at(-1)?.[1];
  if (!packagePath) return null;
  let directory = resolve(nodeModules, packagePath);
  while (directory.startsWith(nodeModules + sep)) {
    try {
      const packageJson = resolve(directory, "package.json");
      const pkg = JSON.parse(readFileSync(packageJson, "utf8"));
      if (pkg.name) return { pkg, packageRoot: directory };
    } catch {}
    const parent = dirname(directory);
    if (parent === directory) break;
    directory = parent;
  }
  return null;
}

function licenseFiles(packageRoot, packageId) {
  const found = [];
  const pending = [packageRoot];
  while (pending.length) {
    const directory = pending.pop();
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      if (entry.isSymbolicLink()) continue;
      const path = resolve(directory, entry.name);
      if (entry.isDirectory()) {
        if (entry.name !== "node_modules" && entry.name !== ".git") pending.push(path);
        continue;
      }
      if (!entry.isFile() || !isLegalFile(entry.name)) continue;
      const content = readFileSync(path);
      if (content.length) found.push({ path, content, name: relative(packageRoot, path).split(sep).join("/") });
    }
  }
  if (found.length) return found.sort((a, b) => a.name.localeCompare(b.name));
  if (exceptions.has(packageId)) {
    const path = exceptions.get(packageId);
    return [{ path, content: readFileSync(path), name: basename(path) }];
  }
  return [];
}

const collector = {
  name: "prism-frontend-bundle-license-notices",
  apply: "build",
  generateBundle(_options, bundle) {
    const packages = new Map();
    for (const item of Object.values(bundle)) {
      if (item.type !== "chunk") continue;
      for (const id of Object.keys(item.modules)) {
        if (!id.includes("node_modules")) continue;
        const resolved = packageForModule(id);
        if (!resolved) continue;
        const { pkg, packageRoot } = resolved;
        if (!pkg.license || pkg.license === "UNSPECIFIED") this.error(`Bundled dependency has no SPDX license declaration: ${pkg.name}@${pkg.version}`);
        const key = `${pkg.name}@${pkg.version}`;
        if (!packages.has(key)) packages.set(key, { name: pkg.name, version: pkg.version, license: pkg.license ?? "UNSPECIFIED", packageRoot, modules: 0 });
        packages.get(key).modules += 1;
      }
    }
    if (!packages.size) this.error("No production dependencies were found in the frontend bundle graph");

    const files = [];
    const notice = [
      "# Prism WebUI bundled third-party notices",
      "",
      "Generated from the production bundler module graph. This inventory covers dependencies actually bundled in the WebUI and includes each package's license and notice text.",
      "",
      `Bundled packages: ${packages.size}. License documents: listed below.`,
      "",
    ];
    for (const pkg of [...packages.values()].sort((a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version))) {
      const id = `${pkg.name}@${pkg.version}`;
      const docs = licenseFiles(pkg.packageRoot, id);
      if (!docs.length) this.error(`Bundled dependency has no distributable license text: ${id}`);
      const slug = `${createHash("sha256").update(id).digest("hex").slice(0, 12)}-${id.replaceAll("/", "__").replaceAll("@", "")}`;
      notice.push(`## ${pkg.name} ${pkg.version}`, "", `- License: ${pkg.license}`, `- Bundled modules: ${pkg.modules}`);
      const paths = [];
      for (const doc of docs.sort((a, b) => a.name.localeCompare(b.name))) {
        const archivePath = `licenses/${slug}/${doc.name.replaceAll("\\", "/")}`;
        files.push({
          package: pkg.name, version: pkg.version, license: pkg.license,
          source_file: relative(root, doc.path).split(sep).join("/"),
          archive_path: archivePath, bytes: doc.content.length,
          sha256: createHash("sha256").update(doc.content).digest("hex"), content: doc.content,
        });
        paths.push(`\`${archivePath}\``);
      }
      notice.push(`- License/notice files: ${paths.join(", ")}`, "");
    }
    mkdirSync(outputRoot, { recursive: true, mode: 0o700 });
    for (const file of files) {
      const target = resolve(outputRoot, file.archive_path);
      if (!target.startsWith(outputRoot + sep)) this.error("License output path escaped output directory");
      mkdirSync(dirname(target), { recursive: true, mode: 0o700 });
      writeFileSync(target, file.content, { mode: 0o600 });
      delete file.content;
    }
    writeFileSync(resolve(outputRoot, "THIRD_PARTY_NOTICES.md"), notice.join("\n") + "\n", { mode: 0o600 });
    writeFileSync(resolve(outputRoot, "license-inventory.json"), JSON.stringify({ schema: "prism-frontend-bundle-licenses-v1", package_count: packages.size, document_count: files.length, files }, null, 2) + "\n", { mode: 0o600 });
  },
};

await build({ root, configFile: resolve(root, "vite.config.ts"), plugins: [collector], build: { write: false } });
console.log("FRONTEND_BUNDLE_LICENSES_COLLECTED");
