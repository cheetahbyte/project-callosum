import { lazy, Suspense } from 'react'
import { ChevronRightIcon, FileIcon } from '@/components/icons'
import { Button } from '@/components/ui/button'
import { SidebarTrigger } from '@/components/ui/sidebar'
import type { Chat, Project } from '@/mock/data'

const Diff = lazy(() => import('@/components/diff'))

export function ChangesView({ chat, project, onBack }: { chat: Chat; project?: Project; onBack: () => void }) {
  const patches = [
    ...new Set([
      ...chat.blocks.filter((block) => block.type === 'diff').map((block) => block.patch),
      ...(chat.subagents ?? []).flatMap((item) =>
        item.blocks.filter((block) => block.type === 'diff').map((block) => block.patch),
      ),
    ]),
  ]
  const changedPaths = [...new Set((chat.subagents ?? []).flatMap((item) => item.changedPaths ?? []))]

  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="pointer-events-none absolute inset-x-0 top-0 z-10 flex h-20 items-start gap-2 bg-linear-to-b from-background from-35% to-transparent p-3 *:pointer-events-auto">
        <SidebarTrigger className="size-8 rounded-full text-muted-foreground" />
        <Button
          variant="ghost"
          size="sm"
          onClick={onBack}
          className="h-8 gap-1 rounded-full px-2.5 text-muted-foreground"
        >
          <ChevronRightIcon className="size-3.5 rotate-180" />
          <span className="max-w-44 truncate">{chat.title}</span>
        </Button>
        <div className="flex h-8 min-w-0 items-center gap-2 text-sm">
          <span className="text-muted-foreground/50">/</span>
          <span className="truncate font-medium">
            {project?.name ?? 'Changes'}
            {chat.branch && <span className="font-normal text-muted-foreground"> · {chat.branch}</span>}
          </span>
          {chat.diffStat && (
            <span className="shrink-0 font-mono text-xs tabular-nums">
              <span className="text-emerald-600 dark:text-emerald-400">+{chat.diffStat.added}</span>{' '}
              <span className="text-destructive">-{chat.diffStat.removed}</span>
            </span>
          )}
        </div>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto w-full max-w-[960px] space-y-6 px-5 pt-20 pb-16">
          {changedPaths.length > 0 && (
            <div className="flex flex-wrap gap-2">
              {changedPaths.map((path) => (
                <span
                  key={path}
                  className="inline-flex items-center gap-1.5 rounded-full border bg-card px-3 py-1 font-mono text-xs text-muted-foreground"
                >
                  <FileIcon className="size-3.5 shrink-0 opacity-70" />
                  <span>{path}</span>
                </span>
              ))}
            </div>
          )}

          {patches.length > 0 ? (
            <div className="space-y-6">
              {patches.map((patch, index) => (
                <Suspense key={index} fallback={<div className="h-64 rounded-[20px] border bg-card" />}>
                  <Diff patch={patch} />
                </Suspense>
              ))}
            </div>
          ) : (
            <p className="py-16 text-center text-sm text-muted-foreground">No changes yet on this branch.</p>
          )}
        </div>
      </div>
    </div>
  )
}
