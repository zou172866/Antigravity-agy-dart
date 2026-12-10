import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const srcRoot = path.resolve(__dirname, '..', 'src');

function walkCSS(dir, out = []) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) {
      walkCSS(full, out);
    } else if (path.extname(ent.name) === '.css') {
      out.push(full);
    }
  }
  return out;
}

const files = walkCSS(srcRoot).sort();
const declared = new Set();

for (const file of files) {
  const text = fs.readFileSync(file, 'utf8');
  for (const m of text.matchAll(/(--[a-zA-Z0-9_-]+)\s*:/g)) {
    declared.add(m[1]);
  }
}

const violations = [];
for (const file of files) {
  const rel = path.relative(path.resolve(__dirname, '..'), file).replaceAll('\\', '/');
  const lines = fs.readFileSync(file, 'utf8').split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    for (const m of line.matchAll(/var\(\s*(--[a-zA-Z0-9_-]+)\s*(,)?/g)) {
      const name = m[1];
      const hasFallback = Boolean(m[2]);
      if (declared.has(name)) continue;
      // MCP App host CSS variables (--color-*) are injected externally and permitted in diagnostics.css with fallbacks.
      if (rel === 'src/diagnostics/diagnostics.css' && name.startsWith('--color-') && hasFallback) {
        continue;
      }
      violations.push(`${rel}:${i + 1}: undefined CSS custom property ${name}`);
    }
  }
}

// Verify @layer order in dashboard/styles/index.css ensures palettes overrides components and popout overrides palettes.
const indexCssPath = path.join(srcRoot, 'dashboard', 'styles', 'index.css');
const indexCss = fs.readFileSync(indexCssPath, 'utf8');
const layerMatch = indexCss.match(/@layer\s+([^;]+);/);
if (!layerMatch) {
  violations.push('src/dashboard/styles/index.css: missing top-level @layer order declaration');
} else {
  const layers = layerMatch[1].split(',').map((s) => s.trim()).filter(Boolean);
  const idxComp = layers.indexOf('components');
  const idxPal = layers.indexOf('palettes');
  const idxPop = layers.indexOf('popout');
  if (idxComp < 0 || idxPal < 0 || idxPop < 0 || !(idxComp < idxPal && idxPal < idxPop)) {
    violations.push(
      `src/dashboard/styles/index.css: invalid @layer order "${layers.join(', ')}" (require components < palettes < popout)`
    );
  }
}

if (violations.length > 0) {
  console.error('CSS variable / layer lint failed:');
  for (const v of violations) console.error('  ' + v);
  process.exit(1);
}

console.log(`lint: scanned ${files.length} CSS files (${declared.size} tokens) — 0 undefined CSS custom properties.`);
