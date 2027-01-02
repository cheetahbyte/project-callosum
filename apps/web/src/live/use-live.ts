import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useSelected } from '@/lib/selected'
import { effortNames, type Chat, type Effort, type ModelCatalog, type ModelChoice } from '@/mock/data'
import type { Store } from '@/store'
import { getAssistantChat, getAssistants, getInfo, getModels, getQuestions, getThread, getThreads, messagePost, post, readRun, Refused, restartHost as postRestartHost, started, unclear, Unreadable, type Post, type Run } from './api'
import { assistantChats, elsewhere, toAssistants, toBlocks, toProjects, toQuestion } from './convert'

const every = 4000
const nothing = () => {}
const unconfirmed = "Callosum didn't confirm this. Check the chat first. Sending the same text again won't start it twice."
const isEffort = (value: string | undefined): value is Effort => !!value && value in effortNames
const modelFields = (choice?: ModelChoice) => ({
  ...(choice?.upstream ? { upstream: choice.upstream } : {}),
  ...(choice?.model ? { model: choice.model } : {}),
  ...(choice?.effort ? { effort: choice.effort } : {}),
})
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
  const roster = useQuery({ queryKey: ['assistants'], queryFn: ({ signal }) => getAssistants(signal), refetchInterval: every, retry })
  const assistant = roster.data?.assistants.find(item => item.id === selected || item.chat?.id === selected)
  const thread = useQuery({ queryKey: ['thread', selected], queryFn: ({ signal }) => assistant ? getAssistantChat(assistant.id, signal) : getThread(selected, signal), refetchInterval: every, enabled: !!roster.data && !!selected && selected !== 'new' && !selected.startsWith('new/'), retry })
  const asked = useQuery({ queryKey: ['questions'], queryFn: ({ signal }) => getQuestions(signal), refetchInterval: every, retry })
  const catalogQuery = useQuery({ queryKey: ['models'], queryFn: ({ signal }) => getModels(signal), staleTime: 60_000, retry })
  const infoQuery = useQuery({ queryKey: ['info'], queryFn: ({ signal }) => getInfo(signal), refetchInterval: 60_000, retry })
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const [choices, setChoices] = useState<Record<string, ModelChoice>>({})
  const [notice, setNotice] = useState<{ key: string; text: string }>()
  const [busy, setBusy] = useState<string>()
  const [accepted, setAccepted] = useState<string>()
  const [stopped, setStopped] = useState<string>()
  const [restarting, setRestarting] = useState(false)
  const sending = useRef(false)
  const doubtful = useRef<Post & { key: string; text: string }>(undefined)
  const current = useRef(selected)
  current.current = selected
  const last = thread.data?.turns.at(-1)
  const refresh = useMemo(() => () => void client.invalidateQueries(), [client])
  const followed = useRun(last?.outcome === 'unfinished' ? last.run_id : undefined, refresh)
  const run = followed?.run
  const threads = list.data?.threads

  const question = asked.data?.questions.find(item => item.conversation_id === (assistant?.chat?.id ?? selected) || item.coding_conversation_id === selected)

  const act = useCallback(async (key: string, text: string, path: string, body: object, done?: (reply: unknown) => Promise<unknown>) => {
    if (sending.current) return
    sending.current = true
    setBusy(key)
    setNotice(undefined)
    const again = doubtful.current
    const attempt = text && again?.key === key && again.text === text ? again : { key, text, path, body }
    try {
      const reply = await post(attempt)
      doubtful.current = undefined
      await done?.(reply)
      await client.invalidateQueries()
      if (text) setDrafts(all => ({ ...all, [key]: '' }))
    } catch (error) {
      doubtful.current = text && unclear(error) ? attempt : undefined
      setNotice({ key, text: !unclear(error) && error instanceof Error ? error.message : text ? unconfirmed : "Callosum didn't confirm this. Check the chat before trying again." })
      void client.invalidateQueries()
    } finally {
      sending.current = false
      setBusy(undefined)
    }
  }, [client])

  const assistants = useMemo(() => toAssistants(roster.data?.assistants ?? []), [roster.data])
  const projects = useMemo(() => toProjects(threads ?? []), [threads])
  const away = followed?.away && last?.outcome === 'unfinished' ? last.run_id : undefined
  const blocks = useMemo(() => [...toBlocks(thread.data?.turns ?? [], run), ...(away ? [elsewhere(away)] : [])], [thread.data, run, away])

  const chats = useMemo(() => {
    const related = assistantChats(roster.data?.assistants ?? [], threads ?? [], asked.data?.questions)
    const all = (threads ?? []).filter(item => !related.some(chat => chat.id === item.id)).map((item): Chat => ({
      id: item.id,
      title: item.title,
      kind: item.project_id ? 'coding' : 'plain',
      projectId: item.project_id,
      status: item.state === 'failed' ? 'failed' : item.state === 'unfinished' && item.progress ? 'running' : 'idle',
      queue: [],
      blocks: [],
    })).concat(related)
    if (!thread.data) return all
    const running = last?.outcome === 'unfinished' && !run?.outcome && (!!run || accepted === last.run_id || all.some(chat => chat.id === (assistant?.id ?? selected) && chat.status === 'running'))
    const open = {
      status: running ? 'running' : last?.outcome === 'failed' ? 'failed' : 'idle',
      working: running && !question && run?.state !== 'streaming',
      question: question ? toQuestion(question) : undefined,
      blocks,
    } as const
    const target = assistant?.id ?? selected
    if (all.some(chat => chat.id === target)) return all.map(chat => (chat.id === target ? { ...chat, ...open } : chat))
    const title = thread.data.turns[0]?.prompt.split('\n')[0]?.slice(0, 80) || 'Chat'
    return [...all, { id: selected, title, kind: 'coding', queue: [], ...open } satisfies Chat]
  }, [threads, roster.data, asked.data, assistant, thread.data, blocks, last, run, selected, accepted, question])

  const missing = thread.error instanceof Refused && thread.error.code !== 'unavailable'
  const error = list.error ?? roster.error ?? asked.error ?? (missing ? null : thread.error)

  const fresh = !selected || selected === 'new' || selected.startsWith('new/')
  const problem = error instanceof Unreadable ? "This page can't read Callosum's answer. They may be different versions." : undefined
  const loaded = fresh ? threads : thread.data
  const chat = chats.find(item => item.id === (assistant?.id ?? selected))
  const stopping = chat?.status === 'running' && stopped === last?.run_id
  const key = fresh ? 'new' : assistant?.id ?? selected

  const catalog = useMemo<ModelCatalog>(() => {
    const data = catalogQuery.data
    if (!data) return { models: [] }
    const def = data.default
    const defaultEffort = isEffort(def?.effort) ? def.effort : undefined
    const models = data.models.map(item => {
      const efforts = item.efforts.filter(isEffort)
      const isDefault = !!def?.model && item.id === def.model && (!def.upstream || item.upstream === def.upstream)
      return { upstream: item.upstream, name: item.id, efforts, standard: isDefault && defaultEffort && efforts.includes(defaultEffort) ? defaultEffort : undefined }
    })
    return {
      models,
      defaultModel: def?.model ? { upstream: def.upstream, model: def.model, effort: defaultEffort } : undefined,
    }
  }, [catalogQuery.data])

  const info = useMemo(() => {
    const data = infoQuery.data
    if (!data) return undefined
    return {
      version: data.version,
      revision: data.revision,
      latestVersion: data.latest_version,
      releaseUrl: data.release_url,
      updateAvailable: !!data.update_available,
      updatePending: !!data.update_pending,
    }
  }, [infoQuery.data])

  const restartHost = useCallback(async (): Promise<string | undefined> => {
    setRestarting(true)
    try {
      await postRestartHost()
      void client.invalidateQueries({ queryKey: ['info'] })
      return undefined
    } catch (error) {
      return error instanceof Error ? error.message : 'Could not restart the host.'
    } finally {
      setRestarting(false)
    }
  }, [client])

  return {
    chats,
    projects,
    assistants,
    selected: assistant?.id ?? selected,
    host: 'Callosum',
    info,
    restarting,
    restartHost,
    sample: false,
    stopping,
    busy: busy === key || stopping,
    notice: notice?.key === key ? notice.text : undefined,
    online: !error,
    problem,
    empty: missing && !fresh ? "This chat isn't on this host" : loaded ? undefined : error ? problem ?? "Callosum isn't responding" : 'loading',
    drafts,
    choices,
    catalog,
    open,
    toggleHost: refresh,
    send: (id, text) => {
      const request = messagePost({ conversationId: id, assistantId: assistant?.id, runId: last?.run_id, running: chat?.status === 'running' }, text, crypto.randomUUID(), choices[id])
      if (request) void act(id, text, request.path, request.body, request.path.endsWith('/steer') ? undefined : async reply => setAccepted(started(reply).run_id))
    },
    stop: id => {
      if (last) void act(id, '', `/runs/${last.run_id}/cancel`, {}, async () => setStopped(last.run_id))
    },
    answer: (id, text) => {
      if (!question) return
      const option = question.options.find(item => item.label === text)
      void act(id, '', `/questions/${question.id}/answer`, option ? { option_id: option.id } : { custom: text })
    },
    create: (text, projectId, worktree) => {
      if (!projectId) return
      void act('new', text, '/start', { request_id: crypto.randomUUID(), project_id: projectId, prompt: text, worktree: !!worktree, ...modelFields(choices.new) }, async reply => {
        const run = started(reply)
        setAccepted(run.run_id)
        await client.prefetchQuery({ queryKey: ['thread', run.conversation_id], queryFn: ({ signal }) => getThread(run.conversation_id, signal) })
        if (current.current === selected) open(run.conversation_id)
      })
    },
    setDraft: (id, text) => setDrafts(all => ({ ...all, [id]: text })),
    choose: (id, choice) => setChoices(all => ({ ...all, [id]: choice })),
    resume: nothing,
    loadOlder: nothing,
    unqueue: nothing,
    addProject: nothing,
    removeProject: nothing,
  }
}
