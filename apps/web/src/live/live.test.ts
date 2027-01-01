import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { applyFrame, Frame, Thread, Threads, type Run } from './api'
import { toBlocks } from './convert'

const sample = (name: string) => readFileSync(new URL(`./samples/${name}`, import.meta.url), 'utf8')
const frames = () => sample('events.ndjson').trim().split('\n').map(line => Frame.assert(JSON.parse(line)))
const turns = () => Thread.assert(JSON.parse(sample('thread.json'))).turns

test('reads the host’s list', () => {
  const { threads } = Threads.assert(JSON.parse(sample('threads.json')))
  assert.deepEqual(threads.map(item => [item.project, item.state, item.progress?.tool]), [['callosum', 'unfinished', 'shell'], ['homelab', 'failed', undefined]])
})

test('refuses a version it does not know', () => {
  assert.throws(() => Threads.assert({ version: 2, threads: [] }))
})

test('splits an answer by bytes and keeps what happened in order', () => {
  const blocks = toBlocks(turns().slice(0, 1))
  assert.deepEqual(blocks.map(block => block.id.split(':').slice(1).join(':')), ['prompt', 'steer:0', 'work', 'text:0', 'text:1', 'changes'])
  assert.deepEqual(blocks.flatMap(block => (block.type === 'text' && block.from === 'assistant' ? [block.text] : [])), ['Ich prüfe das.', 'Fertig.'])
  const work = blocks.find(block => block.type === 'work')
  assert.ok(work?.type === 'work')
  assert.equal(work.label, 'Worked for 1m 12s')
  assert.deepEqual(work.steps, ['Ran commands × 3 · 1 failed', 'Read files × 2'])
})

test('shows a live reply in the last turn and keeps its id when it ends', () => {
  let run: Run = { text: '' }
  const seen = frames().map(frame => {
    run = applyFrame(run, frame)
    const block = toBlocks(turns(), run).at(-1)
    return block?.type === 'text' ? [block.id.split(':').slice(1).join(':'), block.text, block.streaming] : undefined
  })
  assert.deepEqual(seen, [['text:0', 'I added', true], ['text:0', 'I added an entry.', true], ['text:0', 'I added an entry.', false]])
})

test('says so when a failed run has no reason', () => {
  const [turn] = turns()
  const block = toBlocks([{ ...turn!, outcome: 'failed' }]).at(-1)
  assert.ok(block?.type === 'failure')
  assert.equal(block.detail, 'No reason was saved.')
})
