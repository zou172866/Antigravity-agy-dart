import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const srcRoot = path.resolve(__dirname, '..', 'src');

const FORBIDDEN = [
  { name: 'dangerouslySetInnerHTML', re: /\bdangerouslySetInnerHTML\b/ },
  { name: 'innerHTML', re: /\binnerHTML\b/ },
  { name: 'outerHTML', re: /\bouterHTML\b/ },
  { name: 'insertAdjacentHTML', re: /\binsertAdjacentHTML\b/ },
  { name: 'document.write', re: /\bdocument\.write(?:ln)?\b/ },
];

const SCAN_EXTS = new Set(['.ts', '.tsx', '.js', '.jsx', '.mjs', '.cjs']);

function walk(dir, out = []) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) {
      walk(full, out);
    } else if (SCAN_EXTS.has(path.extname(ent.name))) {
      out.push(full);
    }
  }
  return out;
}

if (!fs.existsSync(srcRoot)) {
  console.error(`Source directory not found: ${srcRoot}`);
  process.exit(1);
}

const files = walk(srcRoot).sort();
const violations = [];

for (const file of files) {
  const rel = path.relative(path.resolve(__dirname, '..'), file).replaceAll('\\', '/');
  const lines = fs.readFileSync(file, 'utf8').split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    for (const rule of FORBIDDEN) {
      if (rule.re.test(line)) {
        violations.push(`${rel}:${i + 1}: forbidden ${rule.name}`);
      }
    }
  }
}

if (violations.length > 0) {
  console.error('Unsafe HTML API lint failed:');
  for (const v of violations) console.error('  ' + v);
  process.exit(1);
}

console.log(`lint: scanned ${files.length} source files under web/src — 0 unsafe HTML violations.`);
