import { type } from 'arktype'

export const Threads = type({
  version: '1',
  threads: type({
    id: 'string',
    title: 'string',
    project: 'string',
    'project_id?': 'string',
    workspace: 'string',
    state: 'string',
    'progress?': { 'tool?': 'string' },
  }).array(),
})

export const Thread = type({
  version: '1',
  id: 'string',
  turns: type({
    run_id: 'string',
    prompt: 'string',
    'notification?': 'boolean',
    outcome: 'string',
    answer: 'string',
    steering: type({ state: 'string', content: 'string', 'notification?': 'boolean' }).array(),
    'attachments?': type({ name: 'string' }).array(),
    'failure?': 'string',
    'commentary_ends?': 'number[]',
    'elapsed_ms?': 'number',
    'activity_summary?': type({ tool: 'string', count: 'number', failed: 'number', unknown: 'number' }).array(),
    'changed_paths?': 'string[]',
  }).array(),
})

export const Frame = type({
  cursor: 'number',
  'snapshot?': { status: 'string', 'state?': 'string', 'text?': 'string', 'result?': { outcome: 'string' } },
  'event?': { kind: 'string', 'state?': 'string', 'text?': 'string', 'result?': { outcome: 'string' } },
})

const Problem = type({ error: { code: 'string', message: 'string' } })

export type Turn = typeof Thread.infer.turns[number]

export class Refused extends Error {
  constructor(readonly code: string, message: string) {
    super(message)
  }
}

export class Unreadable extends Error {}

async function get(path: string, signal?: AbortSignal) {
  const response = await fetch(`/api${path}`, { signal })
  if (response.ok) return response
  const problem = Problem(await response.json().catch(() => null))
  if (problem instanceof type.errors) throw new Error(`The server answered with ${response.status}.`)
  throw new Refused(problem.error.code, problem.error.message)
}

function read<T>(value: T | type.errors): T {
  if (value instanceof type.errors) throw new Unreadable(value.summary)
  return value
}

export const getThreads = async (signal?: AbortSignal) => read(Threads(await (await get('/threads', signal)).json()))

export const getThread = async (id: string, signal?: AbortSignal) => read(Thread(await (await get(`/threads/${encodeURIComponent(id)}`, signal)).json()))

export type Run = { state?: string; text: string; outcome?: string }

export function applyFrame(run: Run, frame: typeof Frame.infer): Run {
  const { snapshot, event } = frame
  if (snapshot) return { state: snapshot.state, text: snapshot.text ?? '', outcome: snapshot.status === 'ended' ? snapshot.result?.outcome ?? 'interrupted' : undefined }
  if (event?.kind === 'text') return { ...run, text: run.text + (event.text ?? '') }
  if (event?.kind === 'state') return { ...run, state: event.state }
  if (event?.kind === 'outcome') return { ...run, outcome: event.result?.outcome ?? 'interrupted' }
  return run
}

export async function readRun(id: string, signal: AbortSignal, onChange: (run: Run) => void) {
  const response = await get(`/runs/${encodeURIComponent(id)}/events`, signal)
  const reader = response.body!.pipeThrough(new TextDecoderStream()).getReader()
  let run: Run = { text: '' }
  let rest = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) return run
    const lines = (rest + value).split('\n')
    rest = lines.pop()!
    if (!lines.length) continue
    for (const line of lines) if (line) run = applyFrame(run, read(Frame(JSON.parse(line))))
    onChange(run)
  }
}
