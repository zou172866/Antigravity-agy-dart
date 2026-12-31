// Release tooling only. Run from the Go repository root with a new output directory.
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import assert from 'node:assert/strict'
import { verifyCandidate } from './smoke-beta.mjs'

const out = resolve(process.argv[2])
const native = process.argv[3] === '--native'
const windows = process.argv[3] === '--windows'
assert.ok(process.argv[3] === undefined || native || windows)
const version = JSON.parse(readFileSync('plugin.json')).version
assert.match(version, /^2\.0\.(?:0-beta\.\d+|[1-9]\d*)$/)
for (const script of ['install.sh', 'install.ps1']) {
  assert.ok(readFileSync(script, 'utf8').includes('/releases/download/v' + version), script)
}
const host = process.platform === 'win32' ? 'windows' : process.platform
const arch = process.arch === 'x64' ? 'amd64' : process.arch
const checksums = []
function record(name) {
  const digest = createHash('sha256').update(readFileSync(join(out, name))).digest('hex')
  checksums.push(digest + '  ' + name)
}

function verifyInstall(bin) {
  const root = mkdtempSync(join(tmpdir(), 'agy-beta-'))
  const env = { ...process.env }
  for (const key of Object.keys(env)) {
    if (/^(AGY_|ANTIGRAVITY_|GEMINI_|XDG_|SIDECAR_|CONVERSATION_ID$|PORT$)/i.test(key)) delete env[key]
  }
  Object.assign(env, { HOME: root, USERPROFILE: root, APPDATA: root, LOCALAPPDATA: root,
    GEMINI_HOME: join(root, '.gemini'), AGY_DART_DISABLE_STALL_WATCHDOG: '1',
    AGY_DART_DB_PATH: join(root, 'context.db'), AGY_DART_CONFIG_PATH: join(root, 'config.json'),
    AGY_DART_ISLAND_MUTEX_SUFFIX: 'smoke-' + process.pid })
  const run = (...args) => execFileSync(bin, args, { cwd: root, env, encoding: 'utf8', timeout: 60000 }).trim()
  try {
    assert.equal(run('version'), version)
    verifyCandidate(bin, { ...env, ANTIGRAVITY_WORKSPACE_ROOT: root }, root)
    run('install', '--project')
    const target = join(root, '.agents', 'plugins', 'agy-dart')
    const manifest = JSON.parse(readFileSync(join(target, 'plugin.json')))
    assert.equal(manifest.version, version)
    const shim = join(target, 'bin', host === 'windows' ? 'agy-dart-shim.exe' : 'agy-dart-shim')
    const { mcpServers } = JSON.parse(readFileSync(join(target, 'mcp_config.json')))
    assert.equal(realpathSync(mcpServers.fast.command), realpathSync(shim))
    assert.equal(realpathSync(mcpServers.context.command), realpathSync(shim))
    assert.equal(execFileSync(shim, ['--version'], { cwd: root, env, encoding: 'utf8' }).trim(), version)
    assert.deepEqual(readFileSync(join(target, manifest.logo)), readFileSync('assets/logo.svg'))
    assert.equal(existsSync(join(root, '.gemini', 'config', 'plugins', 'agy-dart')), false)
    run('uninstall', '--project')
    assert.equal(existsSync(join(target, 'plugin.json')), false)
    assert.equal(existsSync(shim), false)
  } finally {
    rmSync(root, { recursive: true, force: true })
  }
}

mkdirSync(out)
execFileSync('go', ['mod', 'verify'], { stdio: 'inherit' })
for (const os of ['darwin', 'linux', 'windows']) {
  for (const cpu of ['amd64', 'arm64']) {
    const local = os === host && cpu === arch
    if ((native && !local) || (windows && os !== 'windows')) continue
    const name = 'agy-dart-' + os + '-' + cpu + (os === 'windows' ? '.exe' : '')
    const dest = join(out, name)
    const build = (pkg, output, ...flags) => execFileSync('go', ['build', '-mod=readonly', '-trimpath', '-buildvcs=false',
      '-ldflags=-s -w', ...flags, '-o', output, './cmd/' + pkg], {
      env: { ...process.env, CGO_ENABLED: '0', GOOS: os, GOARCH: cpu, GOFLAGS: '', GOWORK: 'off' },
      stdio: 'inherit'
    })
    // Keep the download self-contained without writing build artifacts into the checkout.
    const tmp = mkdtempSync(join(tmpdir(), 'agy-shim-'))
    try {
      const shim = join(tmp, 'launcher')
      const overlay = join(tmp, 'overlay.json')
      build('agy-dart-shim', shim)
      writeFileSync(overlay, JSON.stringify({ Replace: { 'internal/installer/shim.embed': shim } }))
      build('agy-dart', dest, '-overlay=' + overlay)
    } finally {
      rmSync(tmp, { recursive: true, force: true })
    }
    if (local) verifyInstall(dest)
    record(name)
    if (!native && !windows) {
      const helper = name.replace('agy-dart-', 'agy-dart-upgrade-')
      build('agy-dart-upgrade', join(out, helper))
      record(helper)
    }
  }
}
assert.equal(checksums.length, native ? 1 : windows ? 2 : 12)
for (const name of ['LICENSE', 'THIRD_PARTY_NOTICES.md']) {
  copyFileSync(name, join(out, name))
  record(name)
}
writeFileSync(join(out, 'SHA256SUMS.txt'), checksums.join('\n') + '\n')
console.log(checksums.join('\n'))
