import { useState } from 'react'
import { BlockView } from '@/components/blocks'
import {
  AlertCircleIcon,
  ArrowUpRightIcon,
  CheckIcon,
  ChevronRightIcon,
  ClockIcon,
  RobotIcon,
  StopIcon,
} from '@/components/icons'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { cn } from '@/lib/utils'
import type { Chat, Project, Subagent, SubagentStatus } from '@/mock/data'

function formatTokens(tokens: number) {
  if (tokens < 1000) return `${tokens}`
  return `${(tokens / 1000).toFixed(1)}k`
}

function statusLabel(status: SubagentStatus) {
  if (status === 'running') return 'Running'
  if (status === 'done') return 'Done'
  if (status === 'failed') return 'Failed'
  return 'Stopped'
}

function subagentSummaryText(subagents: Subagent[]) {
  let running = 0
  let done = 0
  let failed = 0
  for (const item of subagents) {
    if (item.status === 'running') running += 1
    else if (item.status === 'done') done += 1
    else if (item.status === 'failed') failed += 1
  }
  if (running === 0 && failed === 0) return `${done} done`
  return [
    running > 0 ? `${running} running` : null,
    done > 0 ? `${done} done` : null,
    failed > 0 ? `${failed} failed` : null,
  ]
    .filter(Boolean)
    .join(' · ')
}

function orderTree(subagents: Subagent[]) {
  const byParent = new Map<string | undefined, Subagent[]>()
  for (const item of subagents) {
    const key = item.parentId && subagents.some((other) => other.id === item.parentId) ? item.parentId : undefined
    const list = byParent.get(key) ?? []
    list.push(item)
    byParent.set(key, list)
  }
  const ordered: { subagent: Subagent; depth: number }[] = []
  const visit = (parentId: string | undefined, depth: number) => {
    for (const item of byParent.get(parentId) ?? []) {
      ordered.push({ subagent: item, depth })
      visit(item.id, depth + 1)
    }
  }
  visit(undefined, 0)
  return ordered
}

function StatusMark({ status, className }: { status: SubagentStatus; className?: string }) {
  if (status === 'running') return <Spinner className={cn('size-3.5 text-foreground', className)} />
  if (status === 'done') {
    return (
      <span
        className={cn(
          'grid size-3.5 shrink-0 place-items-center rounded-full bg-emerald-600/15 text-emerald-600 dark:bg-emerald-400/15 dark:text-emerald-400',
          className,
        )}
      >
        <CheckIcon className="size-2.5" />
      </span>
    )
  }
  if (status === 'failed') return <AlertCircleIcon className={cn('size-3.5 shrink-0 text-destructive', className)} />
  return <StopIcon className={cn('size-3.5 shrink-0 text-muted-foreground', className)} />
}

function GitBranchGlyph({ className }: { className?: string }) {
  return (
    <svg
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={cn('size-4', className)}
      aria-hidden="true"
    >
      <circle cx="5" cy="3.5" r="1.5" />
      <circle cx="5" cy="12.5" r="1.5" />
      <circle cx="11.5" cy="6" r="1.5" />
      <path d="M5 5v6M11.5 7.5c0 2-1.5 3-6.5 3" />
    </svg>
  )
}

function ChatBubbleGlyph({ className }: { className?: string }) {
  return (
    <svg
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.45"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={cn('size-4', className)}
      aria-hidden="true"
    >
      <path d="M3.2 12.6 4 10.3a4.8 4.8 0 1 1 2 1.8l-2.8.5Z" />
    </svg>
  )
}

function SubagentTranscript({
  subagent,
  chat,
  chats,
  onOpen,
}: {
  subagent: Subagent
  chat: Chat
  chats: Chat[]
  onOpen: (id: string) => void
}) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const syntheticChat: Chat = { ...chat, kind: 'coding', blocks: subagent.blocks }
  return (
    <div className="space-y-4">
      <div className="rounded-xl bg-secondary/60 px-3.5 py-2.5 text-sm leading-relaxed">
        <p className="mb-1 text-xs font-medium text-muted-foreground">Brief</p>
        <p className="text-foreground/90">{subagent.brief}</p>
      </div>
      <div className="[&>div:first-child]:mt-0">
        {subagent.blocks.map((block, index) => (
          <BlockView
            key={block.id}
            block={block}
            previous={subagent.blocks[index - 1]}
            chat={syntheticChat}
            chats={chats}
            expanded={!!expanded[block.id]}
            onExpand={(open) => setExpanded((all) => ({ ...all, [block.id]: open }))}
            onOpen={onOpen}
          />
        ))}
      </div>
      {subagent.changedPaths && subagent.changedPaths.length > 0 && (
        <div className="pt-2">
          <p className="mb-1.5 text-xs font-medium text-muted-foreground">Changed files</p>
          <ul className="space-y-1 font-mono text-xs text-muted-foreground">
            {subagent.changedPaths.map((path) => (
              <li key={path} className="truncate">
                {path}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

type PanelProps = {
  chat: Chat
  project?: Project
  chats: Chat[]
  subagents: Subagent[]
  selectedId: string | null
  onSelect: (id: string | null) => void
  onOpenChat: (id: string) => void
  onOpenChanges: () => void
  className?: string
}

export function SubagentsPanel({
  chat,
  project,
  chats,
  subagents,
  selectedId,
  onSelect,
  onOpenChat,
  onOpenChanges,
  className,
}: PanelProps) {
  const [sideChatId, setSideChatId] = useState<string | null>(null)
  const ordered = orderTree(subagents)
  const activeIndex = selectedId ? ordered.findIndex((entry) => entry.subagent.id === selectedId) : -1
  const selected = activeIndex >= 0 ? ordered[activeIndex]!.subagent : null
  const activeSideChat = sideChatId ? (chat.sideChats?.find((item) => item.id === sideChatId) ?? null) : null

  return (
    <aside aria-label="Summary" className={cn('flex h-full flex-col bg-background', className)}>
      <div className="flex h-14 shrink-0 items-center gap-2 pr-14 pl-5">
        {selected ? (
          <>
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label="Back to summary"
              onClick={() => onSelect(null)}
              className="-ml-2 rounded-full text-muted-foreground"
            >
              <ChevronRightIcon className="size-4 rotate-180" />
            </Button>
            <RobotIcon className="size-4 shrink-0 text-muted-foreground" />
            <div className="min-w-0 flex-1">
              <p className="truncate text-[14px] font-medium">{selected.title}</p>
            </div>
            <div className="flex items-center gap-0.5">
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label="Previous subagent"
                disabled={activeIndex <= 0}
                onClick={() => activeIndex > 0 && onSelect(ordered[activeIndex - 1]!.subagent.id)}
              >
                <ChevronRightIcon className="size-3.5 rotate-180" />
              </Button>
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label="Next subagent"
                disabled={activeIndex >= ordered.length - 1}
                onClick={() => activeIndex < ordered.length - 1 && onSelect(ordered[activeIndex + 1]!.subagent.id)}
              >
                <ChevronRightIcon className="size-3.5" />
              </Button>
            </div>
          </>
        ) : (
          <h2 className="flex-1 text-[16px] font-semibold tracking-tight">Summary</h2>
        )}
      </div>

      {selected ? (
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-5 pt-1 pb-8">
          <div className="mb-4 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-xs text-muted-foreground tabular-nums">
            <span className="inline-flex items-center gap-1.5 font-medium text-foreground">
              <StatusMark status={selected.status} className="size-3" />
              {statusLabel(selected.status)}
            </span>
            <span>·</span>
            <span>{selected.role === 'lead' ? 'Lead' : 'Worker'}</span>
            <span>·</span>
            <span>{selected.model}</span>
            <span>·</span>
            <span className="inline-flex items-center gap-1">
              <ClockIcon className="size-3" />
              {selected.elapsed}
            </span>
            <span>·</span>
            <span>{formatTokens(selected.tokens)} tok</span>
          </div>
          {selected.currentStep && selected.status === 'running' && (
            <p className="mb-4 text-xs text-muted-foreground">{selected.currentStep}</p>
          )}
          <SubagentTranscript subagent={selected} chat={chat} chats={chats} onOpen={onOpenChat} />
        </div>
      ) : (
        <div className="min-h-0 flex-1 space-y-7 overflow-y-auto overscroll-contain px-5 pt-2 pb-10">
          {(project || chat.branch || chat.diffStat) && (
            <section>
              <h3 className="mb-2 text-[13px] font-medium text-muted-foreground">Changes</h3>
              <button
                type="button"
                onClick={onOpenChanges}
                className="group -mx-2 flex w-[calc(100%+1rem)] items-center gap-2.5 rounded-xl px-2 py-1.5 text-left text-[14px] transition-colors outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
              >
                <GitBranchGlyph className="shrink-0 text-foreground/80" />
                <span className="min-w-0 flex-1 truncate">
                  {project?.name ?? 'workspace'}
                  {chat.branch && <span className="text-muted-foreground"> · {chat.branch}</span>}
                </span>
                {chat.diffStat && (
                  <span className="shrink-0 font-mono text-[13px] tabular-nums">
                    <span className="text-emerald-600 dark:text-emerald-400">+{chat.diffStat.added}</span>{' '}
                    <span className="text-destructive">-{chat.diffStat.removed}</span>
                  </span>
                )}
                <ChevronRightIcon className="size-3.5 shrink-0 text-muted-foreground/50 opacity-0 transition-opacity group-hover:opacity-100" />
              </button>
            </section>
          )}

          {chat.sideChats && chat.sideChats.length > 0 && (
            <section>
              <h3 className="mb-2 text-[13px] font-medium text-muted-foreground">Side chats</h3>
              <div className="space-y-1">
                {chat.sideChats.map((item) => (
                  <div key={item.id}>
                    <button
                      type="button"
                      onClick={() => setSideChatId((current) => (current === item.id ? null : item.id))}
                      className="-mx-2 flex w-[calc(100%+1rem)] items-center gap-2.5 rounded-xl px-2 py-1.5 text-left text-[14px] transition-colors hover:bg-accent"
                    >
                      <ChatBubbleGlyph className="shrink-0 text-foreground/80" />
                      <span className="min-w-0 flex-1 truncate">{item.title}</span>
                    </button>
                    {activeSideChat?.id === item.id && (
                      <p className="mt-1 pl-6.5 text-xs leading-relaxed text-muted-foreground">{item.preview}</p>
                    )}
                  </div>
                ))}
              </div>
            </section>
          )}

          <section>
            <h3 className="mb-3 text-[13px] font-medium text-muted-foreground">Subagents</h3>
            <div className="space-y-5">
              <SubagentGroup
                label="Running"
                roots={subagents.filter((item) => !item.parentId && item.status === 'running')}
                all={subagents}
                onSelect={onSelect}
              />
              <SubagentGroup
                label="Failed"
                roots={subagents.filter(
                  (item) => !item.parentId && (item.status === 'failed' || item.status === 'stopped'),
                )}
                all={subagents}
                onSelect={onSelect}
              />
              <SubagentGroup
                label="Done"
                roots={subagents.filter((item) => !item.parentId && item.status === 'done')}
                all={subagents}
                compact
                onSelect={onSelect}
              />
            </div>
          </section>
        </div>
      )}
    </aside>
  )
}

function SubagentGroup({
  label,
  roots,
  all,
  compact,
  onSelect,
}: {
  label: string
  roots: Subagent[]
  all: Subagent[]
  compact?: boolean
  onSelect: (id: string) => void
}) {
  if (roots.length === 0) return null
  return (
    <div>
      <p className="mb-1 flex items-center gap-1.5 text-[11px] font-medium tracking-wide text-muted-foreground/80 uppercase">
        <span>{label}</span>
        <span className="tabular-nums opacity-70">{roots.length}</span>
      </p>
      <ul className="space-y-0.5">
        {roots.map((subagent) => {
          const children = all.filter((item) => item.parentId === subagent.id)
          return (
            <li key={subagent.id}>
              <SubagentRow subagent={subagent} compact={compact} onSelect={onSelect} />
              {children.length > 0 && (
                <ul className="ml-2 space-y-0.5 border-l border-border/80 pl-3">
                  {children.map((child) => (
                    <li key={child.id}>
                      <SubagentRow subagent={child} compact={child.status === 'done'} onSelect={onSelect} />
                    </li>
                  ))}
                </ul>
              )}
            </li>
          )
        })}
      </ul>
    </div>
  )
}

function SubagentRow({
  subagent,
  compact,
  onSelect,
}: {
  subagent: Subagent
  compact?: boolean
  onSelect: (id: string) => void
}) {
  return (
    <button
      type="button"
      onClick={() => onSelect(subagent.id)}
      className="group -mx-2 flex w-[calc(100%+1rem)] items-start gap-2.5 rounded-xl px-2 py-1.5 text-left transition-colors outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="flex h-5 shrink-0 items-center">
        <StatusMark status={subagent.status} />
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-1.5">
          <span
            className={cn(
              'min-w-0 flex-1 truncate text-[14px] leading-5',
              compact ? 'text-foreground/80' : 'font-medium',
            )}
          >
            {subagent.title}
          </span>
          {subagent.role === 'lead' && (
            <span className="shrink-0 rounded-md bg-secondary px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground">
              Lead
            </span>
          )}
          <span className="shrink-0 text-xs text-muted-foreground/80 tabular-nums">{subagent.elapsed}</span>
        </span>
        {!compact && (subagent.status === 'running' || subagent.status === 'failed') && (
          <span
            className={cn(
              'mt-0.5 block truncate text-xs',
              subagent.status === 'failed' ? 'text-destructive/90' : 'text-muted-foreground',
            )}
          >
            {subagent.status === 'running' ? (subagent.currentStep ?? 'Working…') : (subagent.summary ?? 'Failed')}
          </span>
        )}
      </span>
    </button>
  )
}

export function SubagentsDock({
  subagents,
  onInspect,
  onOpenSidebar,
}: {
  subagents: Subagent[]
  onInspect: (id: string) => void
  onOpenSidebar: () => void
}) {
  const primary = subagents.find((item) => item.status === 'running') ?? subagents[0]
  if (!primary) return null
  const running = subagents.some((item) => item.status === 'running')

  return (
    <div className="relative mx-auto mb-2 w-full max-w-[808px] px-5">
      <div className="raised flex w-full items-center gap-2 rounded-full border bg-card/95 py-1.5 pr-2 pl-3 text-xs">
        <button
          type="button"
          onClick={() => (running ? onInspect(primary.id) : onOpenSidebar())}
          className="flex min-w-0 flex-1 items-center gap-2 text-left outline-none"
        >
          {running ? (
            <Spinner className="size-3.5 text-foreground" />
          ) : (
            <RobotIcon className="size-3.5 shrink-0 text-muted-foreground" />
          )}
          <span className="shrink-0 font-medium text-foreground">{subagentSummaryText(subagents)}</span>
          {primary.status === 'running' && (
            <>
              <span className="hidden text-muted-foreground/50 sm:inline">·</span>
              <span className="hidden min-w-0 flex-1 truncate text-muted-foreground sm:inline">
                {primary.currentStep ?? primary.title}
              </span>
            </>
          )}
        </button>
        <Button
          variant="ghost"
          size="icon-xs"
          aria-label="Open summary sidebar"
          onClick={onOpenSidebar}
          className="rounded-full text-muted-foreground"
        >
          <ArrowUpRightIcon className="size-3.5" />
        </Button>
      </div>
    </div>
  )
}

export function SubagentsInline({
  label,
  subagents,
  selectedId,
  onInspect,
}: {
  label?: string
  subagents: Subagent[]
  selectedId: string | null
  onInspect: (id: string | null) => void
}) {
  const active = !!selectedId && subagents.some((item) => item.id === selectedId)
  const running = subagents.some((item) => item.status === 'running')
  return (
    <div className="mt-5">
      <button
        type="button"
        onClick={() => onInspect(null)}
        className={cn(
          'flex items-center gap-1.5 rounded-md text-sm transition-colors hover:text-foreground',
          active ? 'text-foreground' : 'text-muted-foreground',
        )}
      >
        {running ? <Spinner className="size-3.5" /> : <RobotIcon className="size-3.5 shrink-0" />}
        <span>{label ?? subagentSummaryText(subagents)}</span>
        <ChevronRightIcon className="size-3.5" />
      </button>
    </div>
  )
}
