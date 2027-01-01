import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { createHash, generateKeyPairSync, sign } from 'node:crypto'
import { existsSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { homedir, tmpdir } from 'node:os'
import { basename, join, resolve } from 'node:path'
import test from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'
import { pathToFileURL } from 'node:url'

const TARGET_VERSION = '2.0.12'
const TARGET_TAG = 'v' + TARGET_VERSION
const inputs = ['DART_V1_TGZ', 'DART_BRIDGE_TGZ', 'DART_GO_ASSETS']
const sha256 = bytes => createHash('sha256').update(bytes).digest('hex')

function signManifest(entry, privateKey) {
  const payload = [
    'agy-dart-release-manifest-v1',
    `version=${entry.version}`,
    `tag=${entry.tag}`,
    `assetName=${entry.assetName}`,
    `assetUrl=${entry.assetUrl}`,
    `assetSha256=${entry.assetSha256}`
  ].join('\n') + '\n'
  return {
    ...entry,
    signatureAlg: 'ed25519',
    signatureKeyId: 'v1',
    signature: sign(null, Buffer.from(payload, 'utf8'), privateKey).toString('base64')
  }
}

function buildTestManifests(bridgeBytes, bridge19Bytes) {
  const goManifest = JSON.parse(readFileSync(new URL('../latest.json', import.meta.url), 'utf8'))
  assert.equal(goManifest.version, TARGET_VERSION)
  assert.equal(goManifest.assetSha256, sha256(bridgeBytes))
  if (!bridge19Bytes) {
    return { goManifest, bridge19Manifest: null, bridge19PublicKeyPem: undefined }
  }
  const { privateKey, publicKey } = generateKeyPairSync('ed25519')
  const bridge19PublicKeyPem = publicKey.export({ type: 'spki', format: 'pem' }).toString()
  const bridge19Manifest = signManifest({
    version: '1.22.19',
    tag: 'v1.22.19',
    publishedAt: '2027-01-01T08:00:00Z',
    assetName: 'agy-dart-1.22.19.tgz',
    assetUrl: 'https://github.com/zou172866/Antigravity-agy-dart/releases/download/v1.22.19/agy-dart-1.22.19.tgz',
    assetSha256: sha256(bridge19Bytes),
    assetFormat: 'tgz'
  }, privateKey)
  return { goManifest, bridge19Manifest, bridge19PublicKeyPem }
}

function findInstallJournal(home, project) {
  if (!project) {
    const p = join(home, '.agy-dart', 'agy-install.json')
    return existsSync(p) ? p : ''
  }
  const dir = join(home, '.agy-dart', 'projects')
  if (!existsSync(dir)) return ''
  const hit = readdirSync(dir).find(name => name.endsWith('-agy-install.json'))
  return hit ? join(dir, hit) : ''
}

function verifyMcpHandshake(command, args, cwd, exe) {
  return new Promise((resolvePromise, reject) => {
    const child = spawn(command, args, { cwd, stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true })
    let out = ''
    let err = ''
    let settled = false
    const finish = (errVal) => {
      if (settled) return
      settled = true
      clearTimeout(timer)
      try { child.stdin.end() } catch {}
      try { child.kill() } catch {}
      try { execFileSync(exe, ['mcp-daemon', 'stop'], { cwd, windowsHide: true, timeout: 10000 }) } catch {}
      if (errVal) reject(errVal)
      else resolvePromise()
    }
    const timer = setTimeout(() => {
      finish(new Error(`MCP handshake timed out. stdout=${out} stderr=${err}`))
    }, 15000)
    child.stderr.on('data', chunk => { err += chunk.toString('utf8') })
    child.stdout.on('data', chunk => {
      out += chunk.toString('utf8')
      const idx = out.indexOf('\n')
      if (idx === -1) return
      const line = out.slice(0, idx).trim()
      try {
        const msg = JSON.parse(line)
        assert.equal(msg.id, 1)
        assert.equal(msg.result?.serverInfo?.version, TARGET_VERSION)
        finish(null)
      } catch (e) {
        finish(e)
      }
    })
    child.on('error', e => finish(e))
    child.stdin.write(JSON.stringify({
      jsonrpc: '2.0',
      id: 1,
      method: 'initialize',
      params: { protocolVersion: '2024-11-05', capabilities: {}, clientInfo: { name: 'migrate-test', version: '1.0' } }
    }) + '\n')
  })
}

// Run each installer and its updater in a fresh process so native home lookups are isolated too.
if (process.argv[2] === '--sandbox') {
  await exercise(process.argv[3] === 'project', process.argv[4] || 'manual')
  process.exit(0) // The isolated project case runs the real dashboard on port 0.
} else if (process.argv[2] === '--sandbox-step19') {
  await step19ToGo(process.argv[3])
  process.exit(0)
} else {
  const skip = !inputs.every(key => process.env[key]) && 'Provide ' + inputs.join(', ')
  const runs = [
    ['global', 'manual', `v1.22.17 → Go v${TARGET_VERSION} after confirmation (global)`],
    ['project', 'manual', `v1.22.17 → Go v${TARGET_VERSION} after confirmation (project)`]
  ]
  if (process.env.DART_BRIDGE_19_TGZ) {
    runs.push(['global', 'auto19', `v1.22.17 → v1.22.19 → Go v${TARGET_VERSION} automatic chain (global)`])
  }
  if (process.env.DART_V1_18_TGZ) {
    runs.push(['global', 'manual18', `v1.22.18 → Go v${TARGET_VERSION} manual chain (global)`])
  }
  for (const [scope, mode, title] of runs) {
    test(title, { skip }, t => {
      const home = mkdtempSync(join(realpathSync(tmpdir()), 'agy-dart-migration-'))
      t.after(() => rmSync(home, { recursive: true, force: true, maxRetries: 3 }))
      const env = { ...process.env }
      for (const key of Object.keys(env)) {
        if (/^(AGY_|ANTIGRAVITY_|GEMINI_|XDG_|SIDECAR_|NODE_TEST_|CONVERSATION_ID$)/i.test(key)) delete env[key]
      }
      for (const key of [...inputs, ...(process.env.DART_BRIDGE_19_TGZ ? ['DART_BRIDGE_19_TGZ'] : []), ...(process.env.DART_V1_18_TGZ ? ['DART_V1_18_TGZ'] : [])]) {
        env[key] = resolve(env[key])
      }
      Object.assign(env, {
        HOME: home, USERPROFILE: home, APPDATA: home, LOCALAPPDATA: home, TMP: home, TEMP: home, TMPDIR: home,
        GEMINI_HOME: join(home, '.gemini'), PORT: '0', AGY_DART_DISABLE_STALL_WATCHDOG: '1',
        AGY_DART_CONFIG_PATH: join(home, 'config.json'), AGY_DART_DB_PATH: join(home, 'context.db')
      })
      execFileSync(process.execPath, [import.meta.filename, '--sandbox', scope, mode],
        { cwd: home, env, windowsHide: true, timeout: 120000 })
    })
  }
}

async function step19ToGo(statePath) {
  const { sidecarDirectory, goManifest, bridgePath } = JSON.parse(readFileSync(statePath, 'utf8'))
  const bridge = readFileSync(bridgePath)
  const load = name => import(pathToFileURL(join(sidecarDirectory, name)).href)
  const { evaluateAutoInstallEligibility, createPluginUpdater } = await load('version-update.mjs')
  const { createVersionChecker } = await load('version-check.mjs')
  let sawGoFeed = false
  globalThis.fetch = async url => {
    if (String(url).endsWith('/main/go-v2/latest.json')) {
      sawGoFeed = true
      return Response.json(goManifest)
    }
    assert.equal(url, goManifest.assetUrl)
    return new Response(bridge)
  }
  const checker = createVersionChecker({
    useStaticManifest: true,
    getCurrentVersion: () => '1.22.19'
  })
  const relGo = await checker('auto', { source: 'official' })
  assert.equal(sawGoFeed, true)
  assert.equal(relGo.signatureVerified, true)
  assert.equal(evaluateAutoInstallEligibility({ currentVersion: '1.22.19', release: relGo }).eligible, true)
  const updater = createPluginUpdater({ sidecarDirectory, checkVersion: checker })
  const resGo = await updater(TARGET_VERSION, {
    automatic: true,
    expectedAsset: relGo,
    canAutoInstall: () => true,
    source: 'official'
  })
  assert.equal(resGo.status, 'updated', JSON.stringify(resGo))
  assert.equal(resGo.verifiedSha256, goManifest.assetSha256)
}

async function exercise(project, mode) {
  const home = process.cwd()
  assert.match(basename(home), /^agy-dart-migration-/)
  assert.equal(realpathSync(homedir()), home)
  const { DART_V1_TGZ, DART_BRIDGE_TGZ, DART_GO_ASSETS, DART_BRIDGE_19_TGZ, DART_V1_18_TGZ } = process.env
  const initialTgz = mode === 'manual18' ? DART_V1_18_TGZ : DART_V1_TGZ
  if (mode !== 'manual18') {
    assert.equal(sha256(readFileSync(DART_V1_TGZ)), '5084bc6a67789b73ddeb693350022f8a2def1ab6face9e097e09d4e9fcba223c')
  }
  execFileSync('tar', ['-xzf', initialTgz])
  const flags = project ? ['--project'] : ['--mode', 'no-read-hook', '--tool-loading', 'lazy']
  execFileSync(process.execPath, ['package/scripts/install.mjs', 'install', '--no-sync-hosts', ...flags])
  const globalRoot = join(home, '.gemini/config/plugins/agy-dart')
  const root = project ? join(home, '.agents/plugins/agy-dart') : globalRoot
  const json = file => JSON.parse(readFileSync(join(root, file), 'utf8'))
  const local = join(root, 'rules/AGENTS.local.md')
  writeFileSync(local, '# keep this rule\n')
  assert.equal(json('plugin.json').version, mode === 'manual18' ? '1.22.18' : '1.22.17')

  const sidecarDirectory = join(root, 'sidecars/dashboard')
  const load = name => import(pathToFileURL(join(sidecarDirectory, name)).href)
  const bridge = readFileSync(DART_BRIDGE_TGZ)
  const bridge19 = mode === 'auto19' ? readFileSync(DART_BRIDGE_19_TGZ) : null
  const { goManifest, bridge19Manifest, bridge19PublicKeyPem } = buildTestManifests(bridge, bridge19)

  if (mode === 'auto19') {
    const { evaluateAutoInstallEligibility, createPluginUpdater } = await load('version-update.mjs')
    const { createVersionChecker } = await load('version-check.mjs')
    globalThis.fetch = async url => {
      if (String(url).endsWith('/main/latest.json')) return Response.json(bridge19Manifest)
      assert.equal(url, bridge19Manifest.assetUrl)
      return new Response(bridge19)
    }
    const checker17 = createVersionChecker({
      useStaticManifest: true,
      getCurrentVersion: () => '1.22.17',
      manifestPublicKeyPem: bridge19PublicKeyPem
    })
    const rel19 = await checker17('auto', { source: 'official' })
    assert.equal(rel19.signatureVerified, true)
    assert.equal(evaluateAutoInstallEligibility({ currentVersion: '1.22.17', release: rel19 }).eligible, true)
    const updater17 = createPluginUpdater({ sidecarDirectory, checkVersion: checker17 })
    const upd19 = await updater17('1.22.19', {
      automatic: true,
      expectedAsset: rel19,
      canAutoInstall: () => true,
      source: 'official'
    })
    assert.equal(upd19.status, 'updated', JSON.stringify(upd19))
    assert.equal(json('plugin.json').version, '1.22.19')

    // Simulate a real dashboard restart after v1.22.19 lands so ESM loads the new v1.22.19 modules
    // and verifies the production-signed Go manifest with the pinned public key.
    const statePath = join(home, 'step19.json')
    writeFileSync(statePath, JSON.stringify({ sidecarDirectory, goManifest, bridgePath: DART_BRIDGE_TGZ }))
    execFileSync(process.execPath, [import.meta.filename, '--sandbox-step19', statePath],
      { cwd: home, env: process.env, windowsHide: true, timeout: 60000 })
  } else {
    const initialVer = mode === 'manual18' ? '1.22.18' : '1.22.17'
    const expectedFeed = mode === 'manual18' ? '/main/go-v2/latest.json' : '/main/latest.json'
    const { evaluateAutoInstallEligibility } = await load('version-update.mjs')
    const { createUpdateCoordinator } = await load('update-coordinator.mjs')
    const coordinator = createUpdateCoordinator({
      sidecarDirectory,
      getPackageVersion: () => initialVer,
      invalidateVersionCache() {}
    })
    globalThis.fetch = async url => {
      if (String(url).endsWith(expectedFeed)) return Response.json(goManifest)
      assert.equal(url, goManifest.assetUrl)
      return new Response(bridge)
    }
    const release = await coordinator.handleVersionCheck({ mode: 'auto', source: 'official' })
    assert.equal(release.signatureVerified, true)
    assert.equal(release.assetSha256, sha256(bridge))
    const auto = evaluateAutoInstallEligibility({ currentVersion: initialVer, release })
    assert.equal(auto.skipReason, 'majorUpgrade')
    const result = await coordinator.handlePluginUpdate({ version: TARGET_VERSION, source: 'official' })
    assert.equal(result.status, 'updated', JSON.stringify(result))
    assert.equal(result.verifiedSha256, release.assetSha256)
  }

  const platform = process.platform === 'win32' ? 'windows' : process.platform
  const arch = process.arch === 'x64' ? 'amd64' : process.arch
  const ext = platform === 'windows' ? '.exe' : ''
  const asset = `agy-dart-${platform}-${arch}${ext}`
  const bytes = readFileSync(join(DART_GO_ASSETS, asset))
  const exe = join(root, 'bin', 'agy-dart' + ext)
  const shim = join(root, 'bin', 'agy-dart-shim' + ext)
  const sidecar = () => json('sidecars/dashboard/sidecar.json')
  let corrupt = true
  let requests = 0
  globalThis.fetch = async url => {
    requests++
    assert.ok(String(url).endsWith(`/${TARGET_TAG}/${asset}`))
    const body = Buffer.from(bytes)
    if (corrupt) body[body.length - 1] ^= 1
    return new Response(body)
  }
  const { migrate } = await load('migrate-go.mjs')
  const oldCommand = sidecar().command
  await assert.rejects(migrate())
  assert.ok(requests > 0)
  assert.equal(sidecar().command, oldCommand)
  assert.equal(existsSync(exe), false)
  corrupt = false
  if (project) {
    process.argv = [process.execPath, join(sidecarDirectory, 'server.mjs')]
    await load('server.mjs')
    const done = () =>
      existsSync(exe) &&
      existsSync(shim) &&
      Boolean(findInstallJournal(home, true)) &&
      json('plugin.json').displayName === 'agy-dart'
    for (let i = 0; i < 300 && !done(); i++) await delay(100)
    assert.equal(done(), true, 'Timed out waiting for async project migration to finish writing binaries and journal')
  } else {
    await migrate()
  }
  assert.equal(execFileSync(exe, ['version'], { encoding: 'utf8' }).trim(), TARGET_VERSION)
  assert.equal(execFileSync(shim, ['--version'], { encoding: 'utf8' }).trim(), TARGET_VERSION)
  assert.equal(json('plugin.json').version, TARGET_VERSION)
  assert.equal(json('plugin.json').displayName, 'agy-dart')
  assert.ok(findInstallJournal(home, project), 'Install journal missing after migration')
  assert.equal(realpathSync(sidecar().command), realpathSync(exe))
  assert.deepEqual(sidecar().args, ['sidecar'])
  const { fast, context } = json('mcp_config.json').mcpServers
  assert.equal(realpathSync(fast.command), realpathSync(shim))
  assert.equal(realpathSync(context.command), realpathSync(shim))
  assert.equal(Boolean(fast.tools), project)
  assert.equal(context.tools, undefined)
  await verifyMcpHandshake(fast.command, fast.args, home, exe)
  const pre = json('hooks.json')['agy-dart-lifecycle'].PreToolUse[0]
  assert.equal(pre.matcher, project ? 'run_command|read_file|view_file' : 'run_command')
  assert.match(pre.hooks[0].command, /agy-dart(?:\.exe)?["'] hook pre-tool-use$/)
  assert.equal(readFileSync(local, 'utf8'), '# keep this rule\n')
  if (project) assert.equal(existsSync(globalRoot), false)
  const count = requests
  await migrate()
  assert.equal(requests, count)
}
