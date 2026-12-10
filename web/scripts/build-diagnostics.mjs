import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const webDir = path.resolve(__dirname, '..');
const repoRoot = path.resolve(webDir, '..');
const tmpOutDir = path.join(webDir, '.vite-diagnostics-dist');
const outHtmlPath = path.join(repoRoot, 'context', 'ui', 'diagnostics.html');

const APP_INFO_PLACEHOLDER =
  '<script type="application/json" id="agy-app-info">{"name":"agy-dart-diagnostics","version":"__AGY_DART_VERSION__"}</script>';

try {
  await build({
    root: webDir,
    configFile: false,
    logLevel: 'silent',
    esbuild: {
      jsx: 'automatic',
      jsxImportSource: 'preact',
    },
    build: {
      outDir: tmpOutDir,
      emptyOutDir: true,
      target: 'es2020',
      sourcemap: false,
      minify: 'esbuild',
      cssMinify: true,
      cssCodeSplit: false,
      rollupOptions: {
        input: path.join(webDir, 'src', 'diagnostics', 'main.tsx'),
        output: {
          format: 'iife',
          name: 'AgyDartDiagnostics',
          entryFileNames: 'diagnostics.js',
          assetFileNames: 'diagnostics.[ext]',
          inlineDynamicImports: true,
        },
      },
    },
  });

  const emitted = fs.readdirSync(tmpOutDir).sort();
  const jsFile = emitted.find((f) => f.endsWith('.js'));
  const cssFile = emitted.find((f) => f.endsWith('.css'));

  if (!jsFile) {
    throw new Error(`Vite build produced no JS bundle in ${tmpOutDir} (files: ${emitted.join(', ')})`);
  }
  if (!cssFile) {
    throw new Error(`Vite build produced no CSS bundle in ${tmpOutDir} (files: ${emitted.join(', ')})`);
  }

  const rawJs = fs.readFileSync(path.join(tmpOutDir, jsFile), 'utf8').replace(/\r\n/g, '\n').trim();
  const rawCss = fs.readFileSync(path.join(tmpOutDir, cssFile), 'utf8').replace(/\r\n/g, '\n').trim();

  if (/<\/script/i.test(rawJs)) {
    throw new Error('Built diagnostics JS contains unsafe </script sequence');
  }
  if (/<\/style/i.test(rawCss)) {
    throw new Error('Built diagnostics CSS contains unsafe </style sequence');
  }

  const html = [
    '<!DOCTYPE html>',
    '<html lang="en">',
    '<head>',
    '<meta charset="utf-8">',
    '<meta name="viewport" content="width=device-width,initial-scale=1">',
    '<title>agy-dart Diagnostics</title>',
    '<style>',
    rawCss,
    '</style>',
    '</head>',
    '<body>',
    APP_INFO_PLACEHOLDER,
    '<div id="root" class="shell"><div class="empty">Connecting to agy-dart diagnostics…</div></div>',
    '<script>',
    rawJs,
    '</script>',
    '</body>',
    '</html>',
    '',
  ].join('\n');

  const placeholderMatches = html.split(APP_INFO_PLACEHOLDER).length - 1;
  if (placeholderMatches !== 1) {
    throw new Error(`Expected exactly 1 agy-app-info placeholder, got ${placeholderMatches}`);
  }

  fs.mkdirSync(path.dirname(outHtmlPath), { recursive: true });
  fs.writeFileSync(outHtmlPath, html, 'utf8');

  const sizeBytes = Buffer.byteLength(html, 'utf8');
  console.log(
    `build:diagnostics PASS — wrote ${path.relative(repoRoot, outHtmlPath).replaceAll('\\', '/')} (${sizeBytes} bytes, css=${Buffer.byteLength(rawCss, 'utf8')}B, js=${Buffer.byteLength(rawJs, 'utf8')}B)`
  );
} finally {
  fs.rmSync(tmpOutDir, { recursive: true, force: true });
}
