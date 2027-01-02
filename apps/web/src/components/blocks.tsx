import { lazy, Suspense } from 'react'
import { AlertCircleIcon, CheckIcon, ChevronRightIcon, FolderIcon, StopIcon } from '@/components/icons'
import { Markdown } from '@/components/markdown'
import { SubagentsInline } from '@/components/subagents-panel'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Spinner } from '@/components/ui/spinner'
import { cn } from '@/lib/utils'
import type { Block, Chat } from '@/mock/data'

const Diff = lazy(() => import('@/components/diff'))

type Props = {
  block: Block
  previous?: Block
  chat: Chat
  chats: Chat[]
  expanded: boolean
  onExpand: (expanded: boolean) => void
  onOpen: (id: string) => void
  onResume?: () => void
  selectedSubagentId?: string | null
  onInspectSubagent?: (id: string | null) => void
}

export function BlockView({ block, previous, chat, chats, expanded, onExpand, onOpen, onResume, selectedSubagentId, onInspectSubagent }: Props) {
  const bubbles = chat.kind === 'assistant'
  const reply = previous?.type === 'text' && previous.from === 'you'
  const gap = reply ? (bubbles ? 'mt-5' : 'mt-12') : 'mt-5'
  const grouped = bubbles && previous?.type === 'text' && previous.from === 'assistant'

  switch (block.type) {
    case 'time':
      return <p className={cn('-mb-1 text-center text-xs text-muted-foreground', previous && 'mt-10')}>{block.label}</p>

    case 'text':
      if (block.from === 'you') {
        return (
          <div className={cn('flex flex-col items-end gap-1.5', !previous ? 'mt-0' : reply ? 'mt-2' : bubbles ? 'mt-6' : 'mt-12')}>
            <p className={cn(
              'max-w-[85%] rounded-[22px] px-4 py-2.5 text-base leading-6 whitespace-pre-wrap',
              bubbles ? 'bg-(--assistant)/25' : 'bg-secondary',
            )}>
              {block.text}
            </p>
            {!!block.files?.length && <span className="max-w-[85%] truncate pr-1 text-xs text-muted-foreground">{block.files.join(', ')}</span>}
            {block.steered && <span className="pr-1 text-xs text-muted-foreground">Added to the current run</span>}
          </div>
        )
      }
      if (!block.text) return null
      return bubbles ? (
        <div className={cn('max-w-[85%] min-w-0 self-start rounded-[22px] bg-bubble px-4 py-2.5', grouped ? 'mt-1 rounded-tl-md' : gap)}>
          <Markdown text={block.text} streaming={block.streaming} />
        </div>
      ) : (
        <div className={cn('min-w-0', gap)}><Markdown text={block.text} streaming={block.streaming} /></div>
      )

    case 'notice':
      return (
        <Collapsible className={gap} open={expanded} onOpenChange={onExpand}>
          <CollapsibleTrigger className="group flex items-center gap-1.5 rounded-md text-sm text-muted-foreground transition-colors hover:text-foreground">
            {block.label}
            <ChevronRightIcon className="size-3.5 transition-transform group-data-panel-open:rotate-90" />
          </CollapsibleTrigger>
          <CollapsibleContent>
            <pre className="mt-2 rounded-xl bg-secondary p-3.5 font-mono text-xs break-words whitespace-pre-wrap text-muted-foreground">{block.text}</pre>
          </CollapsibleContent>
        </Collapsible>
      )

    case 'work':
      return (
        <Collapsible className={gap} open={expanded} onOpenChange={onExpand}>
          <CollapsibleTrigger className="group flex items-center gap-1.5 rounded-md text-sm text-muted-foreground transition-colors hover:text-foreground">
            {block.busy && <Spinner />}
            {block.label}
            <ChevronRightIcon className="size-3.5 transition-transform group-data-panel-open:rotate-90" />
          </CollapsibleTrigger>
          <CollapsibleContent>
            <ul className="mt-2 space-y-1.5 border-l pl-4 text-sm text-muted-foreground">
              {block.steps.map(step => <li key={step}>{step}</li>)}
            </ul>
          </CollapsibleContent>
        </Collapsible>
      )

    case 'diff':
      return (
        <div className="mt-5">
          <Suspense fallback={<div className="h-64 rounded-[20px] border bg-card" />}><Diff patch={block.patch} /></Suspense>
        </div>
      )

    case 'command':
      return (
        <div className="mt-5 flex items-center gap-2.5">
          {block.status === 'running' && <Spinner />}
          {block.status === 'passed' && <CheckIcon className="size-4 text-emerald-600 dark:text-emerald-400" />}
          {block.status === 'unfinished' && <StopIcon className="size-4 text-muted-foreground" />}
          <code className="truncate font-mono text-[13px]">{block.command}</code>
          <span className="shrink-0 text-[13px] text-muted-foreground">{block.note}</span>
        </div>
      )

    case 'session': {
      const session = chats.find(item => item.id === block.chatId)
      if (!session) return null
      return (
        <button
          onClick={() => onOpen(session.id)}
          className="mt-1 flex w-full max-w-md items-center gap-3 self-start rounded-[22px] rounded-tl-md bg-bubble px-4 py-3 text-left transition-colors outline-none hover:bg-accent focus-visible:ring-3 focus-visible:ring-ring/50"
        >
          {session.status === 'running' ? <Spinner /> : <FolderIcon className="size-4 text-muted-foreground" />}
          <span className="min-w-0 flex-1">
            <span className="block truncate text-sm font-medium">{session.title}</span>
            <span className="block text-xs text-muted-foreground">{session.projectId ? 'Project work' : 'Work'} · {session.status === 'running' ? 'running' : 'finished'}</span>
          </span>
          <ChevronRightIcon className="size-4 text-muted-foreground" />
        </button>
      )
    }

    case 'delegation': {
      const items = (chat.subagents ?? []).filter(item => block.subagentIds.includes(item.id))
      if (items.length === 0) return null
      return <SubagentsInline label={block.label} subagents={items} selectedId={selectedSubagentId ?? null} onInspect={id => onInspectSubagent?.(id)} />
    }

    case 'changes':
      return (
        <Collapsible className="mt-5" open={expanded} onOpenChange={onExpand}>
          <CollapsibleTrigger className="group flex items-center gap-1.5 rounded-md text-sm text-muted-foreground transition-colors hover:text-foreground">
            Changed {block.paths.length} {block.paths.length === 1 ? 'file' : 'files'}
            <ChevronRightIcon className="size-3.5 transition-transform group-data-panel-open:rotate-90" />
          </CollapsibleTrigger>
          <CollapsibleContent>
            <ul className="mt-2 space-y-1.5 border-l pl-4 font-mono text-[13px] break-all text-muted-foreground">
              {block.paths.map(path => <li key={path}>{path}</li>)}
            </ul>
          </CollapsibleContent>
        </Collapsible>
      )

    case 'stopped':
      return <p className="mt-5 text-sm text-muted-foreground">{block.text ?? 'You stopped this run.'}</p>

    case 'failure':
      return <Failure block={block} open={expanded} onOpenChange={onExpand} onResume={onResume} />
  }
}

function Failure({ block, open, onOpenChange, onResume }: { block: Extract<Block, { type: 'failure' }>; open: boolean; onOpenChange: (open: boolean) => void; onResume?: () => void }) {
  return (
    <div role="alert" className="mt-7 flex gap-3">
      <AlertCircleIcon className="mt-0.5 size-5 shrink-0 text-destructive" />
      <div className="min-w-0 flex-1">
        <p className="text-[15px] font-medium">{block.title}</p>
        <p className="mt-1 text-sm text-muted-foreground">{block.detail}</p>
        {(onResume || block.log) && <div className="mt-4 flex gap-2">
          {onResume && <Button onClick={onResume}>Continue</Button>}
          {block.log && <Button variant="ghost" aria-expanded={open} onClick={() => onOpenChange(!open)}>{open ? 'Hide details' : 'Show details'}</Button>}
        </div>}
        {open && <pre className="mt-3 rounded-xl bg-secondary p-3.5 font-mono text-xs whitespace-pre-wrap text-muted-foreground">{block.log}</pre>}
      </div>
    </div>
  )
}
