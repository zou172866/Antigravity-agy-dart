// Copied next to the v1 updater in the compatibility package only.
import { execFile } from 'node:child_process'
import { mkdtemp, readFile, realpath, rm, writeFile } from 'node:fs/promises'
import { homedir, tmpdir } from 'node:os'
import { join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { promisify } from 'node:util'
import { downloadArchiveWithFallback } from './update-archive.mjs'

const run = promisify(execFile)
const root = fileURLToPath(new URL('../../', import.meta.url))
const read = async name => JSON.parse(await readFile(join(root, name), 'utf8'))
const base = 'https://github.com/zou172866/Antigravity-agy-dart/releases/download/v2.0.12/'
const hashes = /* SHA256SUMS */ {}

async function pending() {
  const plugin = await read('plugin.json')
  return plugin.name === 'agy-dart' && plugin.version === '2.0.12' && plugin.displayName === 'agy-dart (Go migration)'
}

export async function migrate() {
  if (!await pending()) return
  const os = process.platform === 'win32' ? 'windows' : process.platform
  const arch = process.arch === 'x64' ? 'amd64' : process.arch
  const name = 'agy-dart-' + os + '-' + arch + (os === 'windows' ? '.exe' : '')
  const expectedSha256 = hashes[name]
  if (!expectedSha256) return 'unsupported'

  // Never redirect a project, custom installation or secondary host to the global slot.
  const here = await realpath(root)
  const home = await realpath(homedir())
  const project = resolve(here, '../../..')
  const global = relative(here, join(home, '.gemini/config/plugins/agy-dart')) === ''
  if (!global && relative(here, join(project, '.agents/plugins/agy-dart')) !== '') {
    return 'manual'
  }

  const bytes = await downloadArchiveWithFallback(base + name, {
    source: 'official', expectedSha256, maxBytes: 32 * 1024 * 1024, timeoutMs: 120_000
  })
  const dir = await mkdtemp(join(tmpdir(), 'agy-dart-2012-'))
  try {
    const exe = join(dir, name)
    await writeFile(exe, bytes, { flag: 'wx', mode: 0o700 })
    if (!await pending() || await realpath(root) !== here) return
    const { mcpServers } = await read('mcp_config.json')
    const eager = server => Object.values(server.tools || {}).some(tool => tool.eager === true)
    const loading = eager(mcpServers.context) ? 'eager' : eager(mcpServers.fast) ? 'fast-eager' : 'lazy'
    // SetToolLoading uses the Go install transaction, detecting the existing
    // hooks without resetting the user's SQLite cutoff or enabling new hosts.
    const scope = global ? ['--no-sync-hosts'] : ['--project']
    await run(exe, ['tool-loading', loading, ...scope], {
      cwd: global ? home : project, windowsHide: true
    })
    if (await pending()) throw new Error('Installation did not complete')
  } finally {
    await rm(dir, { recursive: true, maxRetries: 3 })
  }
}
