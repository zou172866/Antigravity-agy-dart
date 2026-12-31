import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import { apply } from '../dsh/plugin.mjs'

test('macOS island distinguishes a protected parent from a missing one', () => {
  const script = readFileSync(new URL('../sidecars/dashboard/popout-island-mac.js', import.meta.url), 'utf8')
  let errno = 0
  const host = {
    ObjC: { import() {}, bindFunction() {} },
    $: { kill: () => errno ? -1 : 0, __error: () => [errno] }
  }
  vm.runInNewContext(script.slice(0, script.indexOf('function isAntigravityHostApp(')), host)
  assert.equal(host.isParentAlive(123), true)
  errno = 1 // EPERM
  assert.equal(host.isParentAlive(123), true)
  errno = 3 // ESRCH
  assert.equal(host.isParentAlive(123), false)
  const unsupported = {
    ObjC: { import() {}, bindFunction(name) { if (name === '__error') throw new Error('unavailable') } },
    $: { kill: () => -1 }
  }
  vm.runInNewContext(script.slice(0, script.indexOf('function isAntigravityHostApp(')), unsupported)
  assert.equal(unsupported.isParentAlive(123), true, 'unknown errno cannot prove the parent exited')
})

test('DSH recovers direct user restrictions before fitting a long checkpoint and can reopen them', async () => {
  const handlers = new Map()
  apply({ on: (name, fn) => handlers.set(name, fn) })
  const message = (content, kind = 'user') => ({
    type: 'user/message', data: { role: 'user', source: { kind }, content }
  })
  const events = [
    message('禁止修改 inherited.txt'),
    message('禁止修改 generated.txt', 'compact-checkpoint'),
    ...Array.from({ length: 8 }, (_, i) => message('禁止修改 config/rule-' + i + '.yaml'))
  ]
  const session = { id: 'self', inheritedEventCount: 1, seq: events.length, eventAt: i => events[i] }
  const run = async (tool, args, next) => {
    const exec = { name: 'mcp__agy_dart_context__' + tool, arguments: args, agent: { session } }
    const result = await handlers.get('tools/execute')(exec, next)
    assert.equal(exec.arguments, args)
    assert.ok(Buffer.byteLength(JSON.stringify(result.value)) <= 8500)
    return JSON.parse(result.content[0].text)
  }
  const checkpoint = { modifiedFiles: Array.from({ length: 40 }, (_, i) => 'src/' + 'x'.repeat(192) + i) }
  const small = { modifiedFiles: ['a.go'], futureDetails: 'preserve host fields' }
  const short = [{ type: 'text', text: JSON.stringify({ sessionId: 'self', sessionCheckpoint: small }) }]
  const merged = await run('ctx_resume', {}, () => ({ content: short, value: { content: short } }))
  assert.deepEqual(merged.sessionCheckpoint, small)
  const content = [{ type: 'text', text: JSON.stringify({ sessionId: 'self', sessionCheckpoint: checkpoint }) }]
  const saved = await run('ctx_resume', {}, () => ({ content, value: { content } }))
  assert.equal(saved.userConstraintCount, 8)
  assert.ok(saved.userConstraints.length > 0 && saved.userConstraintsOmitted)
  assert.ok(saved.wireTruncated)
  const { sourceId } = saved.userConstraintLookup
  const search = args => run('ctx_search', { sourceId, ...args }, () => assert.fail('native source forwarded'))
  const page = await search({ ord: '1', contextChunks: 2 })
  assert.equal(page.returned, 4)
  const hits = await search({ queries: ['rule-5.yaml'] })
  assert.equal(hits.totalMatches, 1)
  assert.match(hits.hits[0].snippet, /rule-5\.yaml/)
  events[3] = message('禁止修改 replacement.yaml')
  assert.equal((await search({ ord: 0 })).found, false)
})
