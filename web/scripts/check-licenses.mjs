import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webDir = path.resolve(__dirname, '..');
const repoRoot = path.resolve(webDir, '..');

const RUNTIME_ALLOWED_LICENSES = new Set([
  'MIT',
  'BSD-2-Clause',
  'BSD-3-Clause',
  'ISC',
  '0BSD',
]);

const DEV_ALLOWED_LICENSES = new Set([
  'MIT',
  'MIT-0',
  'BSD-2-Clause',
  'BSD-3-Clause',
  'ISC',
  '0BSD',
  'Unlicense',
  'CC0-1.0',
  'CC-BY-4.0',
  'Apache-2.0',
]);

const FORBIDDEN_LICENSE_RE = /\b(A?GPL|LGPL|BUSL|BSL|ELV2|ELASTIC|MPL|SSPL|CPAL|OSL|EPL|CDDL)\b/i;

function stripJsoncTrailingCommas(raw) {
  // Remove trailing commas outside string literals so Bun's JSONC bun.lock parses via JSON.parse.
  let out = '';
  let inString = false;
  let escaped = false;
  for (let i = 0; i < raw.length; i++) {
    const ch = raw[i];
    if (inString) {
      out += ch;
      if (escaped) {
        escaped = false;
      } else if (ch === '\\') {
        escaped = true;
      } else if (ch === '"') {
        inString = false;
      }
      continue;
    }
    if (ch === '"') {
      inString = true;
      out += ch;
      continue;
    }
    if (ch === ',') {
      let j = i + 1;
      while (j < raw.length && /\s/.test(raw[j])) j++;
      if (raw[j] === '}' || raw[j] === ']') {
        continue;
      }
    }
    out += ch;
  }
  return out;
}

function readJson(filePath) {
  return JSON.parse(fs.readFileSync(filePath, 'utf8'));
}

function normalizeLicense(pkgJson) {
  const raw = pkgJson.license;
  if (typeof raw === 'string' && raw.trim()) {
    return raw.trim();
  }
  if (raw && typeof raw === 'object' && typeof raw.type === 'string' && raw.type.trim()) {
    return raw.type.trim();
  }
  if (Array.isArray(pkgJson.licenses) && pkgJson.licenses.length > 0) {
    const types = pkgJson.licenses
      .map((entry) => (typeof entry === 'string' ? entry : entry?.type))
      .filter((v) => typeof v === 'string' && v.trim());
    if (types.length > 0) return types.join(' OR ');
  }
  return '';
}

function isAllowedExpression(expr, allowedSet) {
  if (!expr || FORBIDDEN_LICENSE_RE.test(expr)) return false;
  const cleaned = expr.replace(/[()]/g, '').trim();
  if (allowedSet.has(cleaned)) return true;
  if (/\s+OR\s+/i.test(cleaned)) {
    const parts = cleaned.split(/\s+OR\s+/i).map((p) => p.trim()).filter(Boolean);
    return parts.some((p) => allowedSet.has(p));
  }
  if (/\s+AND\s+/i.test(cleaned)) {
    const parts = cleaned.split(/\s+AND\s+/i).map((p) => p.trim()).filter(Boolean);
    return parts.length > 0 && parts.every((p) => allowedSet.has(p));
  }
  return false;
}

function collectInstalledPackages(nodeModulesDir) {
  const installed = new Map();
  if (!fs.existsSync(nodeModulesDir)) return installed;

  function walk(dir) {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      if (ent.name === '.bin') continue;
      const full = path.join(dir, ent.name);
      if (!ent.isDirectory() && !ent.isSymbolicLink()) continue;
      if (ent.name.startsWith('@')) {
        walk(full);
        continue;
      }
      const pkgPath = path.join(full, 'package.json');
      if (fs.existsSync(pkgPath)) {
        const pkg = readJson(pkgPath);
        if (pkg.name) {
          const list = installed.get(pkg.name) || [];
          list.push({
            name: pkg.name,
            version: pkg.version || '0.0.0',
            license: normalizeLicense(pkg),
            deps: Object.keys(pkg.dependencies || {}),
            optionalDeps: Object.keys(pkg.optionalDependencies || {}),
            dir: full,
          });
          installed.set(pkg.name, list);
        }
      }
      const nested = path.join(full, 'node_modules');
      if (fs.existsSync(nested)) walk(nested);
    }
  }

  walk(nodeModulesDir);
  return installed;
}

const pkgJsonPath = path.join(webDir, 'package.json');
const lockPath = path.join(webDir, 'bun.lock');
const noticesPath = path.join(repoRoot, 'THIRD_PARTY_NOTICES.md');
const nodeModulesDir = path.join(webDir, 'node_modules');

if (!fs.existsSync(lockPath)) {
  console.error(`Missing lockfile: ${lockPath}`);
  process.exit(1);
}
for (const forbiddenLock of ['package-lock.json', 'yarn.lock', 'pnpm-lock.yaml']) {
  if (fs.existsSync(path.join(webDir, forbiddenLock))) {
    console.error(`Forbidden duplicate lockfile found: web/${forbiddenLock}`);
    process.exit(1);
  }
}

const pkgJson = readJson(pkgJsonPath);
const lockData = JSON.parse(stripJsoncTrailingCommas(fs.readFileSync(lockPath, 'utf8')));
const noticesText = fs.readFileSync(noticesPath, 'utf8');
const installed = collectInstalledPackages(nodeModulesDir);

if (installed.size === 0) {
  console.error('web/node_modules is empty. Run `bun install` in web/ first.');
  process.exit(1);
}

const rootDeps = Object.keys(pkgJson.dependencies || {});
const rootDevDeps = Object.keys(pkgJson.devDependencies || {});
const lockPackages = lockData.packages || {};
const lockRoot = lockData.workspaces?.[''] || {};

for (const name of [...rootDeps, ...rootDevDeps]) {
  if (!installed.has(name)) {
    console.error(`Direct dependency ${name} missing from web/node_modules`);
    process.exit(1);
  }
  const inLockRoot =
    Object.prototype.hasOwnProperty.call(lockRoot.dependencies || {}, name) ||
    Object.prototype.hasOwnProperty.call(lockRoot.devDependencies || {}, name);
  if (!inLockRoot || !Object.prototype.hasOwnProperty.call(lockPackages, name)) {
    console.error(`Direct dependency ${name} missing from web/bun.lock`);
    process.exit(1);
  }
}

// Compute transitive closure of bundled runtime dependencies.
const runtimeSet = new Set();
const queue = [...rootDeps];
while (queue.length > 0) {
  const name = queue.shift();
  if (runtimeSet.has(name)) continue;
  runtimeSet.add(name);
  const instances = installed.get(name);
  if (!instances) {
    console.error(`Runtime dependency ${name} is not installed in web/node_modules`);
    process.exit(1);
  }
  for (const inst of instances) {
    for (const child of inst.deps) {
      if (!runtimeSet.has(child)) queue.push(child);
    }
  }
}

const errors = [];
const runtimeSummary = [];
const devLicenseCounts = new Map();

for (const [name, instances] of [...installed.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
  const isRuntime = runtimeSet.has(name);
  for (const inst of instances) {
    if (!inst.license) {
      errors.push(`${name}@${inst.version}: missing license metadata`);
      continue;
    }
    if (FORBIDDEN_LICENSE_RE.test(inst.license)) {
      errors.push(`${name}@${inst.version}: forbidden copyleft/source-available license "${inst.license}"`);
      continue;
    }
    if (isRuntime) {
      if (!isAllowedExpression(inst.license, RUNTIME_ALLOWED_LICENSES)) {
        errors.push(`${name}@${inst.version}: runtime dependency license "${inst.license}" is not strictly MIT/BSD/ISC/0BSD`);
        continue;
      }
      const noticesLower = noticesText.toLowerCase();
      if (!noticesLower.includes(name.toLowerCase())) {
        errors.push(`${name}@${inst.version}: bundled runtime dependency is not attributed in THIRD_PARTY_NOTICES.md`);
        continue;
      }
      runtimeSummary.push(`${name}@${inst.version} (${inst.license})`);
    } else {
      if (!isAllowedExpression(inst.license, DEV_ALLOWED_LICENSES)) {
        errors.push(`${name}@${inst.version}: dev dependency license "${inst.license}" is not in the dev allowlist`);
        continue;
      }
      devLicenseCounts.set(inst.license, (devLicenseCounts.get(inst.license) || 0) + 1);
    }
  }
}

if (errors.length > 0) {
  console.error('Two-tier license audit FAILED:');
  for (const err of errors) console.error('  - ' + err);
  process.exit(1);
}

const devBreakdown = [...devLicenseCounts.entries()]
  .sort((a, b) => a[0].localeCompare(b[0]))
  .map(([lic, count]) => `${lic}: ${count}`)
  .join(', ');

console.log(
  `check:licenses PASS — runtime (${runtimeSummary.length}): [${runtimeSummary.join(', ')}]; dev (${installed.size - runtimeSet.size} packages): {${devBreakdown}}`
);
