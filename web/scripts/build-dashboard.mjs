import fs from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const webRoot = path.resolve(__dirname, '..');
const repoRoot = path.resolve(webRoot, '..');
const uiOutDir = path.join(repoRoot, 'sidecars', 'dashboard', 'ui');
const indexOutPath = path.join(repoRoot, 'sidecars', 'dashboard', 'index.html');

function toLF(text) {
  return text.replace(/\r\n/g, '\n');
}

function assertExactOnce(haystack, needle, label) {
  const count = haystack.split(needle).length - 1;
  if (count !== 1) {
    throw new Error(`dashboard index.html expected ${label} (${needle}) exactly once, found ${count}`);
  }
}

const INDEX_HTML = toLF(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <meta name="theme-color" content="#FFFFFF">
  <meta name="agy-dart-version" content="__AGY_DART_VERSION__">
  <title>agy-dart Context Inspector</title>
  <link rel="icon" type="image/svg+xml" href="/ui/favicon.svg">
  <script src="/ui/theme-init.js"></script>
  <link rel="stylesheet" href="/ui/styles.css">
</head>
<body>
  <div id="app"></div>
  <script src="/preload.js"></script>
  <script type="module" src="/ui/app.js"></script>
</body>
</html>
`);

async function main() {
  await fs.mkdir(uiOutDir, { recursive: true });

  await build({
    root: webRoot,
    configFile: false,
    logLevel: 'silent',
    esbuild: {
      jsx: 'automatic',
      jsxImportSource: 'preact',
    },
    build: {
      outDir: uiOutDir,
      emptyOutDir: false,
      sourcemap: false,
      minify: 'esbuild',
      cssMinify: true,
      target: 'es2020',
      cssCodeSplit: false,
      lib: {
        entry: path.join(webRoot, 'src', 'dashboard', 'main.tsx'),
        formats: ['es'],
        fileName: () => 'app.js',
      },
      rollupOptions: {
        output: {
          entryFileNames: 'app.js',
          chunkFileNames: 'chunk-[name].js',
          assetFileNames: (assetInfo) => {
            if (assetInfo.name && assetInfo.name.endsWith('.css')) {
              return 'styles.css';
            }
            return '[name][extname]';
          },
        },
      },
    },
  });

  await build({
    root: webRoot,
    configFile: false,
    logLevel: 'silent',
    build: {
      outDir: uiOutDir,
      emptyOutDir: false,
      sourcemap: false,
      minify: 'esbuild',
      target: 'es2020',
      lib: {
        entry: path.join(webRoot, 'src', 'dashboard', 'theme-init.ts'),
        name: 'agyThemeInit',
        formats: ['iife'],
        fileName: () => 'theme-init.js',
      },
      rollupOptions: {
        output: {
          entryFileNames: 'theme-init.js',
        },
      },
    },
  });

  await build({
    root: webRoot,
    configFile: false,
    logLevel: 'silent',
    build: {
      outDir: uiOutDir,
      emptyOutDir: false,
      sourcemap: false,
      minify: 'esbuild',
      target: 'es2020',
      lib: {
        entry: path.join(webRoot, 'src', 'dashboard', 'popout-worker.ts'),
        name: 'agyPopoutWorker',
        formats: ['iife'],
        fileName: () => 'popout-worker.js',
      },
      rollupOptions: {
        output: {
          entryFileNames: 'popout-worker.js',
        },
      },
    },
  });

  // Normalize LF endings deterministically on all generated assets.
  for (const name of ['app.js', 'styles.css', 'theme-init.js', 'popout-worker.js']) {
    const filePath = path.join(uiOutDir, name);
    const content = await fs.readFile(filePath, 'utf8');
    await fs.writeFile(filePath, toLF(content), 'utf8');
  }

  // Validate index.html markers & clean output.
  assertExactOnce(INDEX_HTML, '<html lang="en">', 'html open tag');
  assertExactOnce(INDEX_HTML, '<title>agy-dart Context Inspector</title>', 'title tag');
  assertExactOnce(
    INDEX_HTML,
    '<meta name="agy-dart-version" content="__AGY_DART_VERSION__">',
    'version meta tag'
  );
  assertExactOnce(INDEX_HTML, '</head>', 'head close tag');
  if (/\bstyle\s*=|\bon[a-z]+\s*=/i.test(INDEX_HTML)) {
    throw new Error('dashboard index.html contains prohibited inline style= or on*= attribute');
  }

  await fs.writeFile(indexOutPath, INDEX_HTML, 'utf8');

  const [htmlStat, jsStat, cssStat] = await Promise.all([
    fs.stat(indexOutPath),
    fs.stat(path.join(uiOutDir, 'app.js')),
    fs.stat(path.join(uiOutDir, 'styles.css')),
  ]);

  console.log(
    `Built dashboard -> index.html=${htmlStat.size}B, app.js=${jsStat.size}B, styles.css=${cssStat.size}B`
  );
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
