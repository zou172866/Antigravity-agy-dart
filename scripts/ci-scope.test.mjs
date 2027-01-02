import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

test('only pull requests consisting entirely of documentation can skip the platform jobs', t => {
  const home = mkdtempSync(join(tmpdir(), 'agy-ci-scope-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const cwd = join(home, 'repo')
  mkdirSync(cwd)
  // Never inherit a caller's GIT_DIR, work tree or index when making fixture commits.
  const env = {
    PATH: process.env.PATH, HOME: home, USERPROFILE: home, GIT_CONFIG_NOSYSTEM: '1',
    TEMP: home, TMP: home, TMPDIR: home
  }
  const git = (...args) => execFileSync('git', args, { cwd, env, encoding: 'utf8' }).trim()
  const commit = () => {
    git('add', '-A')
    git('-c', 'user.name=CI', '-c', 'user.email=ci@example.org', 'commit', '-qm', 'fixture')
    return git('rev-parse', 'HEAD')
  }
  const script = fileURLToPath(new URL('./ci-scope.mjs', import.meta.url))
  const scope = (base, event = 'pull_request') => execFileSync(process.execPath, [script], {
    cwd, env: { ...env, BASE_SHA: base, GITHUB_EVENT_NAME: event }, encoding: 'utf8'
  }).trim()

  git('init', '-q')
  mkdirSync(join(cwd, 'assets'))
  writeFileSync(join(cwd, 'assets/logo.svg'), 'embedded')
  const base = commit()
  for (const file of ['README.md', 'README.zh-CN.md', 'assets/hero.webp', 'assets/hero.zh-CN.webp']) {
    writeFileSync(join(cwd, file), 'homepage')
  }
  const docs = commit()
  assert.equal(scope(base), 'docs_only=true\nmac_island=false')
  assert.equal(scope(base, 'push'), 'docs_only=false\nmac_island=true')
  assert.equal(scope(base, 'workflow_dispatch'), 'docs_only=false\nmac_island=true')
  assert.equal(scope('0'.repeat(40)), 'docs_only=false\nmac_island=true')
  assert.equal(scope(docs), 'docs_only=false\nmac_island=true')

  writeFileSync(join(cwd, 'README.md'), 'updated')
  writeFileSync(join(cwd, 'main.go'), 'package main')
  const mixed = commit()
  assert.equal(scope(docs), 'docs_only=false\nmac_island=false')

  // The removed name must count even if Git recognizes a rename into a docs path.
  renameSync(join(cwd, 'assets/logo.svg'), join(cwd, 'CHANGELOG.md'))
  const renamed = commit()
  assert.equal(scope(mixed), 'docs_only=false\nmac_island=false')

  // Direct edits or renames involving the standalone macOS island script trigger verify-island-mac.
  mkdirSync(join(cwd, 'sidecars/dashboard'), { recursive: true })
  writeFileSync(join(cwd, 'sidecars/dashboard/popout-island-mac.js'), '// island')
  const macEdit = commit()
  assert.equal(scope(renamed), 'docs_only=false\nmac_island=true')

  mkdirSync(join(cwd, 'docs'), { recursive: true })
  renameSync(join(cwd, 'sidecars/dashboard/popout-island-mac.js'), join(cwd, 'docs/moved.md'))
  commit()
  assert.equal(scope(macEdit), 'docs_only=false\nmac_island=true')
})
