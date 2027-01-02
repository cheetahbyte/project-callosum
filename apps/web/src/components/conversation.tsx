import { useVirtualizer } from '@tanstack/react-virtual'
import { useLayoutEffect, useRef, useState } from 'react'
import { BlockView } from '@/components/blocks'
import { Composer } from '@/components/composer'
import { Face } from '@/components/face'
import { XIcon } from '@/components/icons'
import { MessageRail, type Sent } from '@/components/message-rail'
import { QuestionCard } from '@/components/question-card'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { type Block, type Chat } from '@/mock/data'
import type { Store } from '@/store'
import { cn } from '@/lib/utils'

type Row =
  | { id: string; type: 'starter' | 'waiting' }
  | { id: string; type: 'block'; block: Block; previous?: Block }

const followDistance = 60

function estimate(row: Row) {
  if (row.type !== 'block') return 44
  if (row.block.type === 'diff') return 420
  if (row.block.type === 'delegation') return 120
  if (row.block.type === 'text') return 70 + Math.ceil(row.block.text.length / 90) * 26
  return 42
}

function yours(block: Block, loaded: boolean): Sent[] {
  return block.type === 'text' && block.from === 'you' ? [{ id: block.id, text: block.text, loaded }] : []
}

export function Conversation({
  chat,
  store,
  selectedSubagentId,
  onInspectSubagent,
  aboveComposer,
}: {
  chat: Chat
  store: Store
  selectedSubagentId?: string | null
  onInspectSubagent?: (id: string | null) => void
  aboveComposer?: React.ReactNode
}) {
  const scroller = useRef<HTMLDivElement>(null)
  const following = useRef(true)
  const lastTop = useRef(0)
  const [target, setTarget] = useState<string>()
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const starter = store.assistants.find(item => item.id === chat.startedBy)
  const last = chat.blocks.at(-1)
  const waiting = store.online && chat.status === 'running' && (chat.working ?? (!(last?.type === 'command' && last.status === 'running') && !(last?.type === 'text' && last.streaming && last.text)))
  const older = !!chat.older?.length

  const work = waiting && chat.blocks.find(block => block.type === 'work' && block.current)
  const rows: Row[] = []
  if (starter && !older) rows.push({ id: 'starter', type: 'starter' })
  chat.blocks.forEach((block, index) => {
    if (block === work || (block.type === 'text' && !block.text)) return
    rows.push({ id: block.id, type: 'block', block, previous: chat.blocks[index - 1] ?? chat.older?.at(-1) })
  })
  if (work && work.type === 'work') {
    rows.push({ id: work.id, type: 'block', block: { ...work, busy: true, label: store.stopping ? 'Stopping' : 'Working' } })
  } else if (waiting) rows.push({ id: 'waiting', type: 'waiting' })

  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroller.current,
    getItemKey: index => rows[index]!.id,
    estimateSize: index => estimate(rows[index]!),
    overscan: 10,
    paddingStart: chat.kind === 'assistant' ? 128 : 80,
    paddingEnd: chat.question ? 64 : 40,
    scrollPaddingStart: chat.kind === 'assistant' ? 80 : 32,
    anchorTo: 'end',
    scrollEndThreshold: followDistance,
  })
  virtualizer.shouldAdjustScrollPositionOnItemSizeChange = (item, _, list) => {
    const top = list.scrollOffset ?? 0
    return list.itemSizeCache.has(item.key) ? item.end <= top : item.start < top
  }
  const items = virtualizer.getVirtualItems()
  const height = virtualizer.getTotalSize()

  useLayoutEffect(() => {
    if (following.current) virtualizer.scrollToEnd()
  }, [virtualizer, rows.length, rows.at(-1)?.id, height])

  useLayoutEffect(() => {
    const observer = new ResizeObserver(() => { if (following.current) virtualizer.scrollToEnd() })
    observer.observe(scroller.current!)
    return () => observer.disconnect()
  }, [virtualizer])

  const loadOlder = store.loadOlder
  useLayoutEffect(() => {
    if (!target) return
    const index = rows.findIndex(row => row.id === target)
    if (index < 0) return loadOlder(chat.id, target)
    virtualizer.scrollToIndex(index, { align: 'start' })
    setTarget(undefined)
  }, [virtualizer, loadOlder, chat.id, rows.length, target])

  const sent = [
    ...(chat.older ?? []).flatMap(block => yours(block, false)),
    ...chat.blocks.flatMap(block => yours(block, true)),
  ]
  const view = virtualizer.scrollRect?.height ?? 0
  const top = virtualizer.scrollOffset ?? 0
  const scrolls = height > view + 1
  const atEnd = top + view >= height - 2
  const reading = atEnd ? sent.at(-1) : sent.findLast(message => {
    const index = message.loaded ? rows.findIndex(row => row.id === message.id) : -1
    return index >= 0 && (virtualizer.measurementsCache[index]?.start ?? Infinity) <= top + 160
  }) ?? sent.findLast(message => !message.loaded) ?? sent[0]

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      {scrolls && sent.length > 3 && (
        <MessageRail messages={sent} active={target ?? reading?.id} online={store.online} onJump={id => {
          following.current = false
          setTarget(id)
        }} />
      )}
      <div
        ref={scroller}
        className="min-h-0 flex-1 overflow-x-hidden overflow-y-auto [scrollbar-gutter:stable_both-edges]"
        onScroll={event => {
          const view = event.currentTarget
          if (view.scrollHeight - view.scrollTop - view.clientHeight < followDistance) following.current = true
          else if (view.scrollTop < lastTop.current) following.current = false
          lastTop.current = view.scrollTop
          if (older && store.online && view.scrollTop < 800) store.loadOlder(chat.id)
        }}
      >
        <div className={cn('relative mx-auto flex min-h-full w-full max-w-[808px] flex-col px-5', chat.kind === 'assistant' && 'justify-end')}>
          {older && store.online && <Spinner className="absolute top-14 left-1/2 -translate-x-1/2 text-muted-foreground" aria-label="Loading earlier messages" />}
          <div className="w-full shrink-0" style={{ height }}>
            <div style={{ transform: `translateY(${items[0]?.start ?? 0}px)` }}>
              {items.map(item => {
                const row = rows[item.index]!
                return (
                  <div key={item.key} data-index={item.index} ref={virtualizer.measureElement} className="flex flex-col">
                    {row.type === 'starter' && starter && (
                      <button onClick={() => store.open(starter.id)} className="mb-2 flex items-center gap-1.5 self-end text-xs text-muted-foreground hover:text-foreground">
                        <Face assistant={starter} className="size-5" />
                        From {starter.name}
                      </button>
                    )}
                    {row.type === 'block' && (
                      <BlockView
                        block={row.block}
                        previous={row.previous}
                        chat={chat}
                        chats={store.chats}
                        expanded={!!expanded[row.id]}
                        onExpand={open => setExpanded(all => ({ ...all, [row.id]: open }))}
                        onOpen={store.open}
                        onResume={store.sample ? () => store.resume(chat.id) : undefined}
                        selectedSubagentId={selectedSubagentId}
                        onInspectSubagent={onInspectSubagent}
                      />
                    )}
                    {row.type === 'waiting' && <div className="mt-6 flex items-center gap-2.5 text-sm text-muted-foreground"><Spinner />{store.stopping ? 'Stopping' : 'Working'}</div>}
                  </div>
                )
              })}
            </div>
          </div>
        </div>
      </div>
      {aboveComposer}
      <div className="relative mx-auto w-full max-w-[808px] px-5 pb-7 before:pointer-events-none before:absolute before:inset-x-0 before:-top-8 before:h-8 before:bg-linear-to-t before:from-background before:to-transparent">
        {!store.online && (
          <div role="status" className="relative flex items-center gap-4 px-4 pb-3">
            <p className="min-w-0 flex-1 text-sm text-muted-foreground">
              <span className="block font-medium text-foreground">{store.host} is offline</span>
              {store.problem ?? 'Work there may have continued and will appear here.'}
            </p>
            <Button variant="secondary" className="rounded-full px-3.5" onClick={store.toggleHost}>Try again</Button>
          </div>
        )}
        {chat.queue.map((text, index) => (
          <div key={index} className="relative flex items-center gap-3 px-4 pb-2 text-sm">
            <span className="shrink-0 text-muted-foreground">{chat.status === 'running' ? 'Next' : 'On hold'}</span>
            <span className="min-w-0 flex-1 truncate">{text}</span>
            <Button variant="ghost" size="icon-sm" aria-label={`Remove “${text}”`} onClick={() => store.unqueue(chat.id, index)}><XIcon /></Button>
          </div>
        ))}
        {store.notice && <p role="alert" className="relative px-4 pb-3 text-sm text-destructive">{store.notice}</p>}
        {chat.question ? (
          <QuestionCard question={chat.question} assistant={store.assistants.find(item => item.id === chat.assistantId)} disabled={!store.online || store.busy} onAnswer={text => store.answer(chat.id, text)} />
        ) : (
          <Composer
            value={store.drafts[chat.id] ?? ''}
            onChange={text => store.setDraft(chat.id, text)}
            onSend={(text, queue) => {
              following.current = true
              store.send(chat.id, text, queue)
            }}
            onStop={() => store.stop(chat.id)}
            running={chat.status === 'running'}
            disabled={!store.online}
            busy={store.busy}
            queues={store.sample}
            accent={store.assistants.find(item => item.id === chat.assistantId)?.color}
            catalog={store.catalog}
            choice={store.choices[chat.id] ?? {}}
            onChoose={store.catalog.models.length > 0 ? choice => store.choose(chat.id, choice) : undefined}
            placeholder={chat.status === 'running' ? 'Add to this run' : chat.kind === 'assistant' ? `Message ${chat.title}` : 'Ask for a change'}
          />
        )}
      </div>
    </div>
  )
}
