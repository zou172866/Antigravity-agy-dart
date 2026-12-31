import { spawnSync } from 'node:child_process'

// Keep embedded assets (including logo.svg), rules and release inputs on full CI.
const docs = new Set([
  'README.md', 'README.zh-CN.md', 'assets/hero.webp', 'assets/hero.zh-CN.webp',
  'CHANGELOG.md', 'CHANGELOG.zh-CN.md', 'CHANGELOG-archive.md', 'CHANGELOG-archive.zh-CN.md'
])

function docsOnly() {
  const { GITHUB_EVENT_NAME, BASE_SHA } = process.env
  if (GITHUB_EVENT_NAME !== 'pull_request' || !BASE_SHA) return false

  // HEAD is GitHub's PR merge commit. Include both sides of renames and default
  // to the full suite if the base is unavailable or the diff is incomplete.
  const diff = spawnSync('git', ['diff', '--no-renames', '--name-only', '-z', BASE_SHA, 'HEAD', '--'],
    { encoding: 'utf8' })
  if (diff.status !== 0 || !diff.stdout) return false
  return diff.stdout.slice(0, -1).split('\0').every(file =>
    docs.has(file) || (file.startsWith('docs/') && file.endsWith('.md')))
}

console.log('docs_only=' + docsOnly())
