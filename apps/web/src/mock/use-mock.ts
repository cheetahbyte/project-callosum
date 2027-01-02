import { useCallback, useEffect, useRef, useState } from 'react'
import { useSelected } from '@/lib/selected'
import { accountModel, assistants, type Block, type Chat, type ModelCatalog, type ModelChoice, initialChats, models, pageSize, projects as initialProjects, replies } from './data'

type Stream = { words: string[]; next: number; timer: number }

export type HostVersionInfo = {
  version: string
  revision?: string
  latestVersion?: string
  releaseUrl?: string
  updateAvailable: boolean
  updatePending: boolean
}

export function useMock() {
  const [chats, setChats] = useState(initialChats)
  const [projects, setProjects] = useState(initialProjects)
  const [selected, open] = useSelected('retry')
  const [lastSeen, setLastSeen] = useState<Chat[]>()
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const [choices, setChoices] = useState<Record<string, ModelChoice>>({})
  const streams = useRef(new Map<string, Stream>())
  const pending = useRef(new Map<string, number>())
  const latest = useRef(chats)
  const reply = useRef(0)
  const loading = useRef(new Set<string>())
  latest.current = chats

  const update = useCallback((id: string, change: (chat: Chat) => Chat) => {
    setChats(all => all.map(chat => (chat.id === id ? change(chat) : chat)))
  }, [])

  const finish = useCallback((id: string) => {
    const stream = streams.current.get(id)
    if (stream) clearInterval(stream.timer)
    streams.current.delete(id)
    const next = latest.current.find(chat => chat.id === id)?.queue[0]
    update(id, chat => ({
      ...chat,
      status: 'idle',
      preview: undefined,
      queue: chat.queue.slice(1),
      blocks: chat.blocks.map(block => (block.type === 'text' && block.streaming ? { ...block, streaming: false } : block)),
    }))
    if (next) start.current(id, next)
  }, [update])

  const tick = useCallback((id: string) => {
    const stream = streams.current.get(id)
    if (!stream) return
    if (stream.next >= stream.words.length) return finish(id)
    stream.next += 1
    const text = stream.words.slice(0, stream.next).join('')
    update(id, chat => ({
      ...chat,
      blocks: chat.blocks.map(block => (block.type === 'text' && block.streaming ? { ...block, text } : block)),
    }))
  }, [finish, update])

  const stream = useCallback((id: string, text: string) => {
    update(id, chat => ({ ...chat, status: 'running', blocks: [...chat.blocks, { id: crypto.randomUUID(), type: 'text', from: 'assistant', text: '', streaming: true }] }))
    streams.current.set(id, { words: text.split(/(?<=\s)/), next: 0, timer: window.setInterval(() => tick(id), 45) })
  }, [tick, update])

  const start = useRef((_id: string, _text: string, _answer?: string) => {})
  start.current = (id, text, answer) => {
    update(id, chat => ({
      ...chat,
      status: 'running',
      preview: 'Working on your message',
      question: undefined,
      blocks: [...chat.blocks.filter(block => block.type !== 'failure'), { id: crypto.randomUUID(), type: 'text', from: 'you', text }],
    }))
    const body = answer ?? replies[reply.current++ % replies.length]!
    pending.current.set(id, window.setTimeout(() => {
      pending.current.delete(id)
      stream(id, body)
    }, 900))
  }

  const send = useCallback((id: string, text: string, queue: boolean) => {
    const chat = latest.current.find(item => item.id === id)
    if (!chat) return
    setDrafts(all => ({ ...all, [id]: '' }))
    if (chat.status !== 'running') return start.current(id, text)
    if (queue) return update(id, item => ({ ...item, queue: [...item.queue, text] }))
    update(id, item => {
      const live = item.blocks.findIndex(block => block.type === 'text' && block.streaming)
      const message: Block = { id: crypto.randomUUID(), type: 'text', from: 'you', text, steered: true }
      const blocks = live < 0 ? [...item.blocks, message] : [...item.blocks.slice(0, live), message, ...item.blocks.slice(live)]
      return { ...item, blocks }
    })
  }, [update])

  const stop = useCallback((id: string) => {
    clearInterval(streams.current.get(id)?.timer)
    clearTimeout(pending.current.get(id))
    streams.current.delete(id)
    pending.current.delete(id)
    update(id, chat => ({
      ...chat,
      status: 'idle',
      preview: undefined,
      blocks: [
        ...chat.blocks.map((block): Block => {
          if (block.type === 'text' && block.streaming) return { ...block, streaming: false }
          if (block.type === 'command' && block.status === 'running') return { ...block, status: 'unfinished', note: 'Stopped' }
          return block
        }),
        { id: crypto.randomUUID(), type: 'stopped' },
      ],
    }))
  }, [update])

  const resume = useCallback((id: string) => {
    update(id, chat => ({
      ...chat,
      status: 'running',
      blocks: chat.blocks
        .filter(block => block.type !== 'failure')
        .map((block): Block => (block.type === 'command' ? { ...block, status: 'running', note: '' } : block)),
    }))
    pending.current.set(id, window.setTimeout(() => {
      pending.current.delete(id)
      update(id, chat => ({
        ...chat,
        blocks: chat.blocks.map((block): Block => (block.type === 'command' ? { ...block, status: 'passed', note: 'Passed in 2.1s' } : block)),
      }))
      stream(id, 'The test passes now. Queued messages wait after a failure or a stop, and continue after a run that succeeded.')
    }, 2200))
  }, [stream, update])

  useEffect(() => {
    let ticks = 0
    const steps = [
      'Running go test ./internal/avatar -run TestUploadRetryTimeout',
      'Verifying 2nd attempt succeeds after transient timeout',
      'Checking 400 validation errors fail without retrying',
      'Waiting for timeout injection assertions to complete',
    ]
    const timer = window.setInterval(() => {
      ticks += 1
      setChats(all => all.map(chat => {
        if (chat.id !== 'retry' || chat.status !== 'running' || !chat.subagents) return chat
        return {
          ...chat,
          subagents: chat.subagents.map(sub => {
            if (sub.status !== 'running') return sub
            const seconds = (sub.id === 'sub-retry-lead' ? 48 : 19) + ticks * 3
            const elapsed = seconds < 60 ? `${seconds}s` : `${Math.floor(seconds / 60)}m ${seconds % 60}s`
            return {
              ...sub,
              tokens: sub.tokens + (sub.id === 'sub-retry-lead' ? 140 : 210),
              elapsed,
              currentStep: sub.id === 'sub-tests' ? steps[ticks % steps.length] : sub.currentStep,
            }
          }),
        }
      }))
    }, 3000)
    return () => clearInterval(timer)
  }, [])

  const answer = useCallback((id: string, text: string) => {
    start.current(id, text, "Thanks. I'll do that for all 3 and check each one afterwards. You'll find the result here.")
  }, [])

  const loadOlder = useCallback((id: string, until?: string) => {
    if (loading.current.has(id) || !latest.current.find(chat => chat.id === id)?.older?.length) return
    loading.current.add(id)
    setTimeout(() => {
      loading.current.delete(id)
      update(id, chat => {
        const older = chat.older ?? []
        const target = older.findIndex(block => block.id === until)
        const from = Math.max(0, Math.min(older.length, target < 0 ? older.length : target) - pageSize)
        return { ...chat, blocks: [...older.slice(from), ...chat.blocks], older: older.slice(0, from) }
      })
    }, 500)
  }, [update])

  const toggleHost = useCallback(() => {
    setLastSeen(current => (current ? undefined : latest.current))
  }, [])

  const create = useCallback((text: string, projectId?: string, _worktree?: boolean) => {
    const id = crypto.randomUUID()
    const title = text.split('\n')[0]!.slice(0, 48)
    const chat: Chat = { id, title, kind: projectId ? 'coding' : 'plain', projectId, status: 'idle', queue: [], blocks: [] }
    setChats(all => [chat, ...all])
    setChoices(all => ({ ...all, [id]: all.new ?? {}, new: {} }))
    setDrafts(all => ({ ...all, new: '' }))
    open(id)
    start.current(id, text)
  }, [open])

  const unqueue = useCallback((id: string, index: number) => {
    update(id, chat => ({ ...chat, queue: chat.queue.filter((_, item) => item !== index) }))
  }, [update])

  const addProject = useCallback((name: string) => {
    setProjects(all => [...all, { id: crypto.randomUUID(), name }])
  }, [])

  const removeProject = useCallback((id: string) => setProjects(all => all.filter(project => project.id !== id)), [])
  const choose = useCallback((id: string, choice: ModelChoice) => setChoices(all => ({ ...all, [id]: choice })), [])
  const setDraft = useCallback((id: string, text: string) => setDrafts(all => ({ ...all, [id]: text })), [])

  const catalog: ModelCatalog = { models, defaultModel: { model: accountModel } }
  const preview = typeof window !== 'undefined' ? new URLSearchParams(window.location.search).get('update') : null
  const [mockInfo, setMockInfo] = useState<HostVersionInfo>(() => preview === 'pending'
    ? { version: '0.3.1', updateAvailable: false, updatePending: true }
    : preview === 'available'
      ? { version: '0.3.1', latestVersion: '0.4.0', releaseUrl: 'https://github.com/cheetahbyte/project-callosum/releases/tag/v0.4.0', updateAvailable: true, updatePending: false }
      : { version: '0.3.1', updateAvailable: false, updatePending: false })
  const [restarting, setRestarting] = useState(false)
  const restartHost = useCallback(async (): Promise<string | undefined> => {
    setRestarting(true)
    await new Promise(resolve => setTimeout(resolve, 800))
    setMockInfo(cur => ({ version: cur.updatePending ? '0.4.0' : cur.version, updateAvailable: false, updatePending: false }))
    setRestarting(false)
    return undefined
  }, [])

  return { host: 'MiniPC', info: mockInfo as HostVersionInfo | undefined, restarting, restartHost, sample: true, stopping: false, busy: false, notice: undefined as string | undefined, problem: undefined as string | undefined, empty: undefined as string | undefined, assistants, chats: lastSeen ?? chats, projects, selected, online: !lastSeen, drafts, choices, catalog, choose, open, send, stop, resume, answer, loadOlder, toggleHost, create, unqueue, addProject, removeProject, setDraft }
}
