import { spawnSync } from 'node:child_process'

// Keep embedded assets (including logo.svg), rules and release inputs on full CI.
const docs = new Set([
  'README.md', 'README.zh-CN.md', 'assets/hero.webp', 'assets/hero.zh-CN.webp',
  'CHANGELOG.md', 'CHANGELOG.zh-CN.md', 'CHANGELOG-archive.md', 'CHANGELOG-archive.zh-CN.md'
])

// verify-island-mac executes only sidecars/dashboard/popout-island-mac.js via osascript.
const macIslandInputs = new Set([
  'sidecars/dashboard/popout-island-mac.js',
  '.github/workflows/ci.yml',
  'scripts/ci-scope.mjs',
  'scripts/ci-scope.test.mjs'
])

function changedFiles() {
  const { GITHUB_EVENT_NAME, BASE_SHA } = process.env
  if (GITHUB_EVENT_NAME !== 'pull_request' || !BASE_SHA) return null

  // HEAD is GitHub's PR merge commit. Include both sides of renames and default
  // to the full suite if the base is unavailable or the diff is incomplete.
  const diff = spawnSync('git', ['diff', '--no-renames', '--name-only', '-z', BASE_SHA, 'HEAD', '--'],
    { encoding: 'utf8' })
  if (diff.status !== 0 || !diff.stdout) return null
  return diff.stdout.slice(0, -1).split('\0')
}

const files = changedFiles()
const docsOnly = files !== null && files.every(file =>
  docs.has(file) || (file.startsWith('docs/') && file.endsWith('.md')))
const macIsland = files === null || files.some(file => macIslandInputs.has(file))

console.log('docs_only=' + docsOnly)
console.log('mac_island=' + macIsland)
