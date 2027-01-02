import assert from 'node:assert/strict'
import { test } from 'node:test'
import { renderToStaticMarkup } from 'react-dom/server'
import type { Block, Chat } from '@/mock/data'
import { BlockView } from './blocks'

const chat: Chat = { id: 'chat', title: 'Chat', kind: 'coding', status: 'idle', queue: [], blocks: [] }
const render = (block: Block, expanded: boolean) =>
  renderToStaticMarkup(<BlockView block={block} chat={chat} chats={[]} expanded={expanded} onExpand={() => {}} onOpen={() => {}} />)

test('shows a notification as an update whose output opens on request', () => {
  const block: Block = { id: 'notice', type: 'notice', label: 'Background command exited with code 3', text: '<b>tests failed</b>' }
  const closed = render(block, false)
  assert.match(closed, /Background command exited with code 3/)
  assert.doesNotMatch(closed, /tests failed|Added to the current run/)
  assert.match(render(block, true), /&lt;b&gt;tests failed&lt;\/b&gt;/)
})

test('linked assistant project work reuses the session card without a sample project name', () => {
  const session: Chat = { ...chat, id: 'work', title: 'Garden checks', projectId: 'garden', startedBy: 'ada', status: 'running' }
  const markup = renderToStaticMarkup(<BlockView block={{ id: 'link', type: 'session', chatId: 'work' }} chat={chat} chats={[session]} expanded={false} onExpand={() => {}} onOpen={() => {}} />)
  assert.match(markup, /Garden checks/)
  assert.match(markup, /Project work/)
  assert.doesNotMatch(markup, /project-callosum/)
})
