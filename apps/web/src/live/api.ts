import { type } from 'arktype'

export const Threads = type({
  version: '1',
  threads: type({
    id: 'string',
    title: 'string',
    project: 'string',
    'project_id?': 'string',
    'project_path?': 'string',
    workspace: 'string',
    state: 'string',
    'progress?': { 'tool?': 'string' },
  }).array(),
})

const Work = type({
  project_id: 'string', project_name: 'string', workspace: 'string',
  conversation_id: 'string', run_id: 'string', outcome: 'string',
})

export const Assistants = type({
  version: '1',
  assistants: type({
    id: 'string', name: 'string', avatar: {
      color: 'string', 'shape?': 'string', 'material?': 'string', 'version?': 'number', 'id?': 'string', 'name?': 'string',
      'body?': { path: 'string' }, 'eyes?': { x: 'number', y: 'number', spacing: 'number', scale: 'number' },
      'palette?': 'Record<string, string>',
      'features?': type({ id: 'string', path: 'string', fill: 'string', 'raise?': 'number' }).array(),
      'mouth?': { x: 'number', y: 'number', width: 'number' },
    },
    'chat?': { id: 'string', state: 'string', 'progress?': { 'tool?': 'string' } },
    'work?': Work.array(),
  }).array(),
})

export const Thread = type({
  version: '1',
  id: 'string',
  turns: type({
    run_id: 'string',
    prompt: 'string',
    'notification?': 'boolean',
    'project_session_reply?': 'boolean',
    'project_work?': Work.array(),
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

export const Questions = type({
  version: '1',
  questions: type({
    id: 'string',
    conversation_id: 'string',
    'coding_conversation_id?': 'string',
    question: 'string',
    options: type({ id: 'string', label: 'string', 'preview?': 'string' }).array(),
    'recommended?': 'string',
    'reason?': 'string',
  }).array(),
})

export const Models = type({
  version: '1',
  upstreams: 'string[]',
  models: type({
    upstream: 'string',
    id: 'string',
    efforts: 'string[]',
  }).array(),
  'default?': {
    'upstream?': 'string',
    'model?': 'string',
    'effort?': 'string',
  },
})

export const Info = type({
  version: 'string',
  'revision?': 'string',
  'latest_version?': 'string',
  'release_url?': 'string',
  'update_available?': 'boolean',
  'update_pending?': 'boolean',
})

const Started = type({ run: { run_id: 'string', conversation_id: 'string' } })

const Problem = type({ error: { code: 'string', message: 'string' } })

export type Turn = typeof Thread.infer.turns[number]

export class Refused extends Error {
  constructor(readonly code: string, message: string) {
    super(message)
  }
}

export class Unreadable extends Error {}

async function call(path: string, init: RequestInit) {
  const response = await fetch(`/api${path}`, init)
  if (response.ok) return response
  const problem = Problem(await response.json().catch(() => null))
  if (problem instanceof type.errors) throw new Error(`The server answered with ${response.status}.`)
  throw new Refused(problem.error.code, problem.error.message)
}

const get = (path: string, signal?: AbortSignal) => call(path, { signal })

function read<T>(value: T | type.errors): T {
  if (value instanceof type.errors) throw new Unreadable(value.summary)
  return value
}

export const getThreads = async (signal?: AbortSignal) => read(Threads(await (await get('/threads', signal)).json()))

export const getThread = async (id: string, signal?: AbortSignal) => read(Thread(await (await get(`/threads/${encodeURIComponent(id)}`, signal)).json()))

export const getQuestions = async (signal?: AbortSignal) => read(Questions(await (await get('/questions', signal)).json()))

export const getInfo = async (signal?: AbortSignal) => read(Info(await (await get('/info', signal)).json()))

export const restartHost = async () => (await call('/restart', { method: 'POST' })).json()

export const getAssistants = async (signal?: AbortSignal) => read(Assistants(await (await get('/assistants', signal)).json()))

export const getAssistantChat = async (id: string, signal?: AbortSignal) => read(Thread(await (await get(`/assistants/${encodeURIComponent(id)}/chat`, signal)).json()))

export const getModels = async (signal?: AbortSignal) => read(Models(await (await get('/models', signal)).json()))

export type Post = { path: string; body: object }

export const post = async ({ path, body }: Post): Promise<unknown> =>
  (await call(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })).json()

export const started = (reply: unknown) => read(Started(reply)).run

export const unclear = (error: unknown) => !(error instanceof Refused) || error.code === 'uncertain'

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

export function messagePost(
  target: { conversationId: string; assistantId?: string; runId?: string; running: boolean },
  text: string,
  requestId: string,
  model?: { upstream?: string; model?: string; effort?: string },
): Post | undefined {
  const { conversationId, assistantId, runId, running } = target
  const extra = {
    ...(model?.upstream ? { upstream: model.upstream } : {}),
    ...(model?.model ? { model: model.model } : {}),
    ...(model?.effort ? { effort: model.effort } : {}),
  }
  if (assistantId && !running) return { path: `/assistants/${encodeURIComponent(assistantId)}/chat`, body: { request_id: requestId, prompt: text, ...extra } }
  if (!runId) return
  return running
    ? { path: `/runs/${encodeURIComponent(runId)}/steer`, body: { request_id: requestId, message: text } }
    : { path: '/continue', body: { request_id: requestId, conversation_id: conversationId, expected_run_id: runId, prompt: text, ...extra } }
}
