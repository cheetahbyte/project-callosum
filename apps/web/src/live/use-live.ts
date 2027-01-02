import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo, useState } from 'react'
import { useSelected } from '@/lib/selected'
import type { Chat, ModelChoice } from '@/mock/data'
import type { Store } from '@/store'
import { getThread, getThreads, readRun, Refused, Unreadable, type Run } from './api'
import { elsewhere, toBlocks, toProjects } from './convert'

const every = 4000
const nothing = () => {}
const drafts: Record<string, string> = {}
const choices: Record<string, ModelChoice> = {}
const retry = (count: number, error: Error) => count < 1 && !(error instanceof Refused || error instanceof Unreadable)

const wait = (ms: number, signal: AbortSignal) => new Promise<void>(resolve => {
  const timer = setTimeout(resolve, ms)
  signal.addEventListener('abort', () => {
    clearTimeout(timer)
    resolve()
  }, { once: true })
})

function useRun(id: string | undefined, onEnd: () => void) {
  const [state, setState] = useState<{ id: string; run?: Run }>()

  useEffect(() => {
    if (!id) return
    const stop = new AbortController()
    const follow = async () => {
      for (let delay = 500; !stop.signal.aborted; delay = Math.min(delay * 2, 5000)) {
        try {
          const run = await readRun(id, stop.signal, next => {
            delay = 500
            setState({ id, run: next })
          })
          if (run.outcome) return onEnd()
        } catch (error) {
          if (error instanceof Refused && error.code === 'not_owner') setState({ id })
          else if (error instanceof Refused && error.code !== 'unavailable' || error instanceof Unreadable) return
        }
        await wait(delay, stop.signal)
      }
    }
    void follow()
    return () => stop.abort()
  }, [id, onEnd])

  return state && state.id === id ? { run: state.run, away: !state.run } : undefined
}

export function useLive(): Store {
  const client = useQueryClient()
  const [selected, open] = useSelected('')
  const list = useQuery({ queryKey: ['threads'], queryFn: ({ signal }) => getThreads(signal), refetchInterval: every, retry })
  const thread = useQuery({ queryKey: ['thread', selected], queryFn: ({ signal }) => getThread(selected, signal), refetchInterval: every, enabled: !!selected, retry })
  const last = thread.data?.turns.at(-1)
  const refresh = useMemo(() => () => void client.invalidateQueries(), [client])
  const followed = useRun(last?.outcome === 'unfinished' ? last.run_id : undefined, refresh)
  const run = followed?.run
  const threads = list.data?.threads

  const projects = useMemo(() => toProjects(threads ?? []), [threads])
  const away = followed?.away && last?.outcome === 'unfinished' ? last.run_id : undefined
  const blocks = useMemo(() => [...toBlocks(thread.data?.turns ?? [], run), ...(away ? [elsewhere(away)] : [])], [thread.data, run, away])

  const chats = useMemo(() => {
    const all = (threads ?? []).map((item): Chat => ({
      id: item.id,
      title: item.title,
      kind: item.project_id ? 'coding' : 'plain',
      projectId: item.project_id,
      status: item.state === 'failed' ? 'failed' : item.state === 'unfinished' && item.progress ? 'running' : 'idle',
      queue: [],
      blocks: [],
    }))
    if (!thread.data) return all
    const running = last?.outcome === 'unfinished' && !run?.outcome && (!!run || all.some(chat => chat.id === selected && chat.status === 'running'))
    const open = {
      status: running ? 'running' : last?.outcome === 'failed' ? 'failed' : 'idle',
      working: running && run?.state !== 'streaming',
      blocks,
    } as const
    if (all.some(chat => chat.id === selected)) return all.map(chat => (chat.id === selected ? { ...chat, ...open } : chat))
    const title = thread.data.turns[0]?.prompt.split('\n')[0]?.slice(0, 80) || 'Chat'
    return [...all, { id: selected, title, kind: 'coding', queue: [], ...open } satisfies Chat]
  }, [threads, thread.data, blocks, last?.outcome, run, selected])

  const missing = thread.error instanceof Refused && thread.error.code !== 'unavailable'
  const error = list.error ?? (missing ? null : thread.error)

  return {
    chats,
    projects,
    assistants: [],
    selected,
    host: 'Callosum',
    readOnly: true,
    online: !error,
    problem: error instanceof Unreadable ? "This page can't read Callosum's answer. They may be different versions." : undefined,
    empty: !selected ? 'Choose a chat to read it' : missing ? "This chat isn't on this host" : thread.data || error ? undefined : 'loading',
    drafts,
    choices,
    open,
    toggleHost: refresh,
    choose: nothing,
    send: nothing,
    stop: nothing,
    resume: nothing,
    answer: nothing,
    loadOlder: nothing,
    create: nothing,
    unqueue: nothing,
    addProject: nothing,
    removeProject: nothing,
    setDraft: nothing,
  }
}
