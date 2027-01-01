// node scripts/package-v1-migration.mjs <v1.22.17 tgz> <v2.0.12 SHA256SUMS.txt> <output dir>
// Build from the published v1 runtime so that a failed download leaves a working plugin.
import assert from 'node:assert/strict'
import { execFileSync, execSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { copyFileSync, constants, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'

const TARGET_VERSION = '2.0.12'
const TARGET_ASSETS = new Set([
  'agy-dart-darwin-amd64',
  'agy-dart-darwin-arm64',
  'agy-dart-linux-amd64',
  'agy-dart-linux-arm64',
  'agy-dart-windows-amd64.exe',
  'agy-dart-windows-arm64.exe'
])

const [archive, sums, out] = process.argv.slice(2).map(p => resolve(p))
const digest = file => createHash('sha256').update(readFileSync(file)).digest('hex')
assert.equal(digest(archive), '5084bc6a67789b73ddeb693350022f8a2def1ab6face9e097e09d4e9fcba223c')
assert.equal(digest(sums), '3e1bee5c4becd2db83a2e63a4acf9de5653099c84e4abcc6002350c95b939319')
const hashes = {}
for (const line of readFileSync(sums, 'utf8').trim().split(/\r?\n/)) {
  const [hash, name] = line.split('  ')
  if (TARGET_ASSETS.has(name)) hashes[name] = hash
}
assert.equal(Object.keys(hashes).length, TARGET_ASSETS.size)

const work = mkdtempSync(join(tmpdir(), 'dart-bridge-'))
try {
  execFileSync('tar', ['-xzf', archive], { cwd: work })
  const cwd = join(work, 'package')
  const dashboard = 'sidecars/dashboard/'
  function editJSON(file, edit) {
    const target = join(cwd, file)
    const data = JSON.parse(readFileSync(target))
    edit(data)
    writeFileSync(target, JSON.stringify(data, null, 2) + '\n')
  }
  function replace(file, before, after) {
    const target = join(cwd, dashboard, file)
    const src = readFileSync(target, 'utf8')
    assert.equal(src.split(before).length, 2, file)
    writeFileSync(target, src.replace(before, () => after))
  }
  for (const file of ['plugin.json', 'package.json']) {
    editJSON(file, data => {
      assert.equal(data.version, '1.22.17')
      data.version = TARGET_VERSION
      if (file === 'plugin.json') data.displayName = 'agy-dart (Go migration)'
    })
  }
  const moduleName = dashboard + 'migrate-go.mjs'
  editJSON('scripts/package-manifest.json', data => data.runtimeFiles.push(moduleName))
  const template = readFileSync(new URL('migrate-go.mjs', import.meta.url), 'utf8')
  writeFileSync(join(cwd, moduleName), template.replace('/* SHA256SUMS */ {}', JSON.stringify(hashes)))

  // Only a direct dashboard restart after the confirmed v1 update may start the transfer.
  replace('server.mjs', 'if (isDirectRun) {', `let goMigration = 'pending'
if (isDirectRun) {
  import('./migrate-go.mjs').then(m => m.migrate()).then(
    status => { goMigration = status || 'ready' },
    () => { goMigration = 'retry' }
  )`)
  replace('server.mjs', 'stats.version = getPackageVersion();',
    'stats.version = getPackageVersion(); stats.goMigration = goMigration;')
  replace('index.html', '<header class="topbar">', '<header class="topbar"><div id="go-migration" role="status"></div>')
  replace('ui/app.js', 'cachedStats = s;', `cachedStats = s;
            const notice = document.getElementById('go-migration');
            if (notice && s.goMigration) {
              const messages = currentLang === 'zh'
                ? {
                    pending: '正在下载并校验 Go 版，请保持面板开启。',
                    ready: 'Go 版已安装，请重启 Antigravity。',
                    retry: '迁移未完成。重启面板重试，或按发布说明手动安装。',
                    manual: '此目录仍在使用 Node 兼容版。请按发布说明手动迁移。',
                    unsupported: '当前平台没有 Go 安装包，继续使用 Node 兼容版。'
                  }
                : {
                    pending: 'Downloading and verifying Go. Keep this panel open.',
                    ready: 'Go installed. Restart Antigravity.',
                    retry: 'Migration incomplete. Restart the panel to retry or follow the release instructions.',
                    manual: 'This directory still uses Node. Follow the release instructions to migrate manually.',
                    unsupported: 'No Go build for this platform. Still using Node.'
                  };
              notice.textContent = messages[s.goMigration];
            }`)
  const filename = `agy-dart-${TARGET_VERSION}.tgz`
  execSync('npm pack --offline --ignore-scripts --silent', { cwd, windowsHide: true })
  copyFileSync(join(cwd, filename), join(out, filename), constants.COPYFILE_EXCL)
  console.log(digest(join(out, filename)), filename)
} finally {
  rmSync(work, { recursive: true, maxRetries: 3 })
}
