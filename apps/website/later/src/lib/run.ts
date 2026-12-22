import { useCallback, useEffect, useRef, useState } from 'react'
import type { CallState } from '../components/Mark'
import { sleep } from './hooks'

export interface Row { id: number; kind: 'call' | 'request' | 'note'; tool?: string; target: string; state?: CallState }
export interface Message { id: number; from: 'you' | 'agent'; kind: 'prompt' | 'question' | 'steer' | 'answer' | 'result'; text: string; state?: 'pending' | 'delivered' }
type Step = { tool: string; target: string; ms: number } | 'request' | 'reply'

export const suggestions = {
  ask: ['How far along are you?', 'What have you changed so far?'],
  steer: ['Stop after three attempts', 'Log every retry too'],
}
const prompt = 'Make uploads retry, and get the tests passing.'
const opening: Step[] = [
  'request', { tool: 'grep', target: '"Upload(" in *.go', ms: 1100 },
  'request', { tool: 'read', target: 'upload.go', ms: 1300 },
  'request', { tool: 'edit', target: 'upload.go', ms: 1500 },
  'request', { tool: 'shell', target: 'go test ./...', ms: 6500 },
  'request', 'reply',
]

/**
 * A scripted replay of specs 0012 and 0013: questions are answered beside the run from a
 * snapshot of its progress; steering waits for the call in flight, then joins the next request.
 */
export function useRun(start: boolean) {
  const [rows, setRows] = useState<Row[]>([])
  const [messages, setMessages] = useState<Message[]>([])
  const [crossing, setCrossing] = useState<{ id: number; back: boolean }[]>([])
  const [done, setDone] = useState(false)
  const [started, setStarted] = useState(false)
  const s = useRef({ token: 0, id: 0, rows: [] as Row[], messages: [] as Message[] })

  const row = (r: Omit<Row, 'id'>) => {
    const next = { ...r, id: ++s.current.id }
    s.current.rows = [...s.current.rows, next]
    setRows(s.current.rows)
    return next.id
  }
  const settle = (id: number, state: CallState) => {
    s.current.rows = s.current.rows.map((r) => (r.id === id ? { ...r, state } : r))
    setRows(s.current.rows)
  }
  const say = (m: Omit<Message, 'id'>) => {
    s.current.messages = [...s.current.messages, { ...m, id: ++s.current.id }]
    setMessages(s.current.messages)
    const id = s.current.id
    setCrossing((c) => [...c.slice(-3), { id, back: m.from === 'agent' }])
  }

  const play = useCallback(async () => {
    const token = ++s.current.token
    const live = () => s.current.token === token
    Object.assign(s.current, { rows: [], messages: [] })
    setRows([]); setDone(false); setStarted(true); setCrossing([])
    say({ from: 'you', kind: 'prompt', text: prompt })
    await sleep(700)
    const pending = () => s.current.messages.filter((m) => m.state === 'pending')
    let plan = [...opening]
    while (live() && plan.length) {
      const step = plan.shift()!
      if (step === 'request') {
        const due = pending()
        if (due.length) {
          const ids = due.map((m) => m.id)
          s.current.messages = s.current.messages.map((m) => (ids.includes(m.id) ? { ...m, state: 'delivered' } : m))
          setMessages(s.current.messages)
          row({ kind: 'note', target: `Changing course` })
          plan = [
            ...due.map((m): Step => ({ tool: 'edit', target: 'upload.go', ms: 1500 })),
            'request', { tool: 'shell', target: 'go test ./...', ms: 4500 }, 'request', 'reply',
          ]
        }
        const id = row({ kind: 'request', target: 'Asking the model', state: 'running' })
        await sleep(1000)
        if (!live()) return
        settle(id, 'confirmed')
      } else if (step === 'reply') {
        if (pending().length) {
          row({ kind: 'note', target: 'Not finished yet, you changed the plan' })
          plan = ['request']
          continue
        }
        const asked = s.current.messages.filter((m) => m.kind === 'steer').map((m) => `“${m.text}”`)
        say({ from: 'agent', kind: 'result', text: `Uploads now retry, and the tests pass.${asked.length ? ` I also took in ${asked.join(' and ')}.` : ''}` })
        setDone(true)
      } else if (pending().length) {
        row({ kind: 'call', ...step, state: 'not started' })
        plan = ['request']
      } else {
        const id = row({ kind: 'call', tool: step.tool, target: step.target, state: 'running' })
        await sleep(step.ms)
        if (!live()) return
        settle(id, 'confirmed')
      }
    }
  }, [])

  useEffect(() => { if (start) void play() }, [start, play])
  useEffect(() => () => { s.current.token++ }, [])

  const ask = async (text: string) => {
    const token = s.current.token
    const calls = s.current.rows.filter((r) => r.kind === 'call')
    const finished = calls.filter((r) => r.state === 'confirmed')
    const busy = calls.find((r) => r.state === 'running')
    const edits = finished.filter((r) => r.tool === 'edit').length
    say({ from: 'you', kind: 'question', text })
    await sleep(1500)
    if (s.current.token !== token) return
    const progress = `${finished.length || 'No'} tool ${finished.length === 1 ? 'call has' : 'calls have'} finished${busy ? `, and the ${busy.tool} call was still running when you asked` : ''}.`
    const changes = edits ? `Just upload.go, edited ${edits === 1 ? 'once' : `${edits} times`}.` : 'Nothing yet.'
    say({ from: 'agent', kind: 'answer', text: /chang|edit|file|touch/i.test(text) ? changes : progress })
  }
  const steer = (text: string) => {
    say({ from: 'you', kind: 'steer', text, state: 'pending' })
  }
  return { rows, messages, crossing, done, started, play, ask, steer }
}
