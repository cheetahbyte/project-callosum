type Content =
  | { type: 'time'; label: string }
  | { type: 'text'; from: 'you' | 'assistant'; text: string; streaming?: boolean; steered?: boolean; files?: string[] }
  | { type: 'notice'; label: string; text: string }
  | { type: 'work'; current?: boolean; busy?: boolean; label: string; steps: string[] }
  | { type: 'diff'; patch: string }
  | { type: 'command'; command: string; status: 'running' | 'passed' | 'unfinished'; note: string }
  | { type: 'session'; chatId: string }
  | { type: 'delegation'; subagentIds: string[]; label?: string }
  | { type: 'changes'; paths: string[] }
  | { type: 'stopped'; text?: string }
  | { type: 'failure'; title: string; detail: string; log: string }

export type Block = Content & { id: string }

export type SubagentStatus = 'running' | 'done' | 'failed' | 'stopped'

export type Subagent = {
  id: string
  parentId?: string
  role: 'lead' | 'worker'
  title: string
  brief: string
  status: SubagentStatus
  model: string
  tokens: number
  elapsed: string
  currentStep?: string
  summary?: string
  changedPaths?: string[]
  blocks: Block[]
}

export type Question = {
  title: string
  options: { label: string; reason?: string; recommended?: boolean }[]
}

export type Chat = {
  id: string
  title: string
  kind: 'assistant' | 'coding' | 'plain'
  assistantId?: string
  projectId?: string
  startedBy?: string
  status: 'idle' | 'running' | 'failed'
  working?: boolean
  preview?: string
  directQuestion?: string
  question?: Question
  queue: string[]
  blocks: Block[]
  older?: Block[]
  branch?: string
  diffStat?: { added: number; removed: number }
  sideChats?: { id: string; title: string; preview: string }[]
  subagents?: Subagent[]
}

type SampleSubagent = Omit<Subagent, 'blocks'> & { blocks: Content[] }
type Sample = Omit<Chat, 'blocks' | 'subagents'> & { blocks: Content[]; subagents?: SampleSubagent[] }

export type Assistant = {
  face?: { definition: import('@orbiq-one/bot-mascot/mount').AvatarDefinition; material?: string }
  id: string
  name: string
  color: string
  done: { title: string; detail: string }[]
  memory: string[]
}

export type Project = { id: string; name: string; detail?: string; worktrees?: boolean }

export const assistants: Assistant[] = [
  {
    id: 'crumble',
    name: 'Crumble',
    color: '#dba679',
    done: [
      { title: 'Nightly upload check', detail: '11 of 14 restored' },
      { title: 'Clean up old worktrees', detail: 'Removed 6, kept 2 with changes' },
      { title: 'Weekly dependency check', detail: 'Nothing needs updating' },
    ],
    memory: [
      'Keep worktrees that still have uncommitted changes.',
      'Report the nightly check in the morning, not at night.',
      'Ask before replacing anything a member uploaded.',
    ],
  },
  {
    id: 'johannes',
    name: 'Johannes',
    color: '#7f9fe0',
    done: [{ title: 'Changelog for 0.9', detail: '14 entries' }],
    memory: ['Release notes use plain language and short sentences.'],
  },
]

export const projects: Project[] = [
  { id: 'callosum', name: 'project-callosum', worktrees: true },
  { id: 'homelab', name: 'homelab' },
]

export const effortNames = { off: 'Off', minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', xhigh: 'Extra high' }

export type Effort = keyof typeof effortNames

export type ModelOption = { upstream?: string; name: string; efforts: Effort[]; standard?: Effort }

export type ModelChoice = { upstream?: string; model?: string; effort?: Effort }

export type ModelCatalog = { models: ModelOption[]; defaultModel?: { upstream?: string; model?: string; effort?: Effort } }

export const accountModel = 'Opus 5.6'

export const models: ModelOption[] = [
  { name: 'Opus 5.6', efforts: ['off', 'low', 'medium', 'high', 'xhigh'], standard: 'medium' },
  { name: 'Sonnet 5.6', efforts: ['off', 'low', 'medium', 'high'], standard: 'medium' },
  { name: 'Haiku 5.5', efforts: ['off', 'low', 'medium'], standard: 'low' },
  { name: 'GPT-6.3 Astra', efforts: ['off', 'minimal', 'low', 'medium', 'high', 'xhigh'], standard: 'medium' },
  { name: 'DeepSeek', efforts: [] },
]

const uploadPatch = `diff --git a/internal/avatar/upload.go b/internal/avatar/upload.go
--- a/internal/avatar/upload.go
+++ b/internal/avatar/upload.go
@@ -34,9 +34,15 @@ func (c *Client) Upload(ctx context.Context, avatar Avatar) error {
 	if err := avatar.Validate(); err != nil {
 		return err
 	}
 
-	err := c.put(ctx, avatar)
-	return err
+	var err error
+	for attempt := range maxAttempts {
+		if err = c.put(ctx, avatar); !isTimeout(err) {
+			return err
+		}
+		wait(ctx, attempt)
+	}
+	return err
 }
 
 func isTimeout(err error) bool {
`

const queuePatch = `diff --git a/internal/queue/queue.go b/internal/queue/queue.go
--- a/internal/queue/queue.go
+++ b/internal/queue/queue.go
@@ -51,6 +51,9 @@ func (q *Queue) Finish(result Result) {
 	q.mu.Lock()
 	defer q.mu.Unlock()
 
+	if result != Succeeded {
+		q.held = true
+	}
 	q.running = false
 	q.notify()
 }
`

const longChat: Content[] = Array.from({ length: 150 }, (_, index): Content[] => {
  const step = index + 1
  return [
    { type: 'text', from: 'you', text: step % 4 === 0 ? `Step ${step}: move the next service, but keep the old one running until the new one has answered for a full day. I want to be able to go back.` : `Step ${step}: what's next?` },
    { type: 'work', label: `Read ${2 + (step % 3)} files`, steps: ['compose.yaml', 'caddy/Caddyfile', 'backup/restore.sh', 'README.md'].slice(0, 2 + (step % 3)) },
    { type: 'text', from: 'assistant', text: step % 3 === 0
      ? `Service ${step} is moved. This is what changed:\n\n- The data is on the new disk\n- The old container is stopped, **not** deleted\n- The backup includes it from tonight\n\n\`\`\`yaml\nservices:\n  app-${step}:\n    restart: unless-stopped\n    volumes:\n      - /srv/app-${step}:/data\n\`\`\``
      : `Service ${step} answers on the new machine. I compared the file counts on both sides and they match.` },
    ...(step % 10 === 0 ? [{ type: 'diff', patch: uploadPatch } as const] : []),
    { type: 'command', command: `docker compose ps app-${step}`, status: 'passed', note: 'Passed in 0.4s' },
  ]
}).flat()

const backoffPatch = `diff --git a/internal/retry/wait.go b/internal/retry/wait.go
--- a/internal/retry/wait.go
+++ b/internal/retry/wait.go
@@ -12,7 +12,11 @@ func Wait(ctx context.Context, attempt int) error {
-	delay := baseDelay << attempt
+	delay := min(baseDelay<<attempt, maxDelay)
+	jitter := time.Duration(rand.Int64N(int64(delay / 4)))
 	timer := time.NewTimer(delay + jitter)
 	defer timer.Stop()
`

const retrySubagents: SampleSubagent[] = [
  {
    id: 'sub-audit',
    role: 'worker',
    title: 'Audit avatar upload callers',
    brief: 'Find every caller of avatar.Client.Upload and check whether any caller wraps errors or assumes a single HTTP attempt.',
    status: 'done',
    model: 'Haiku 5.5',
    tokens: 8420,
    elapsed: '14s',
    summary: 'Found 2 call sites (HTTP handler and nightly repair job). Neither retries on its own; both expect context cancellation to stop immediately.',
    blocks: [
      { type: 'work', label: 'Searched 18 files', steps: ['grep "Upload(" internal/', 'read internal/http/avatar.go', 'read internal/jobs/repair.go', 'read internal/avatar/client.go'] },
      { type: 'text', from: 'assistant', text: 'Only two callers invoke `Client.Upload`:\n\n1. `internal/http/avatar.go:88` — user upload endpoint, 15s request timeout\n2. `internal/jobs/repair.go:41` — nightly restore job, passes background context\n\nNeither caller wraps `Upload` in its own retry loop, so retrying inside `Upload` is safe and will not multiply attempts.' },
    ],
  },
  {
    id: 'sub-retry-lead',
    role: 'lead',
    title: 'Implement timeout retry & backoff',
    brief: 'Add bounded retry for timeout errors in internal/avatar/upload.go, add jittered backoff in internal/retry/wait.go, and verify with a test that fails without the fix.',
    status: 'running',
    model: 'Opus 5.6',
    tokens: 21640,
    elapsed: '48s',
    currentStep: 'Waiting on timeout injection test worker',
    changedPaths: ['internal/avatar/upload.go', 'internal/retry/wait.go'],
    blocks: [
      { type: 'work', label: 'Read 3 files', steps: ['internal/avatar/upload.go', 'internal/avatar/client.go', 'internal/retry/wait.go'] },
      { type: 'text', from: 'assistant', text: 'I updated `Upload` to retry only on `isTimeout(err)` up to `maxAttempts`, and delegated the backoff jitter and timeout test to two workers.' },
      { type: 'diff', patch: uploadPatch },
      { type: 'command', command: 'go test ./internal/avatar -count=1', status: 'running', note: 'Running' },
    ],
  },
  {
    id: 'sub-backoff',
    parentId: 'sub-retry-lead',
    role: 'worker',
    title: 'Add exponential backoff jitter',
    brief: 'Cap exponential backoff in internal/retry/wait.go at maxDelay and add up to 25% random jitter.',
    status: 'done',
    model: 'Sonnet 5.6',
    tokens: 11280,
    elapsed: '22s',
    summary: 'Capped backoff at maxDelay and added 25% jitter in internal/retry/wait.go. Existing retry tests pass.',
    changedPaths: ['internal/retry/wait.go'],
    blocks: [
      { type: 'work', label: 'Read 2 files', steps: ['internal/retry/wait.go', 'internal/retry/wait_test.go'] },
      { type: 'diff', patch: backoffPatch },
      { type: 'command', command: 'go test ./internal/retry', status: 'passed', note: 'Passed in 0.6s' },
      { type: 'text', from: 'assistant', text: 'Backoff now caps at `maxDelay` with up to 25% jitter and respects `ctx.Done()` immediately.' },
    ],
  },
  {
    id: 'sub-tests',
    parentId: 'sub-retry-lead',
    role: 'worker',
    title: 'Write timeout injection test',
    brief: 'Add a table-driven test in internal/avatar/upload_test.go that fails on timeout without retry, succeeds on the 2nd attempt with retry, and does not retry 400 validation errors.',
    status: 'running',
    model: 'Sonnet 5.6',
    tokens: 9810,
    elapsed: '19s',
    currentStep: 'Running go test ./internal/avatar -run TestUploadRetryTimeout',
    changedPaths: ['internal/avatar/upload_test.go'],
    blocks: [
      { type: 'work', label: 'Read 2 files', steps: ['internal/avatar/upload_test.go', 'internal/avatar/upload.go'] },
      { type: 'text', from: 'assistant', text: 'Added `TestUploadRetryTimeout` with a fake transport that times out twice then returns 200, plus a 400 case that asserts a single attempt.' },
      { type: 'command', command: 'go test ./internal/avatar -run TestUploadRetryTimeout -v', status: 'running', note: 'Running' },
    ],
  },
  {
    id: 'sub-metrics',
    role: 'worker',
    title: 'Verify Prometheus retry counter',
    brief: 'Check whether avatar_upload_retries_total is exported and covered by the metrics registry test.',
    status: 'failed',
    model: 'Haiku 5.5',
    tokens: 4120,
    elapsed: '11s',
    summary: 'Failed: metrics test requires CALLOSUM_METRICS=1 or a registered test collector.',
    blocks: [
      { type: 'work', label: 'Read 2 files', steps: ['internal/metrics/avatar.go', 'internal/metrics/registry_test.go'] },
      { type: 'command', command: 'go test ./internal/metrics -run TestAvatarRetries', status: 'unfinished', note: 'Exit code 1' },
      {
        type: 'failure',
        title: 'Test registry returned nil collector',
        detail: 'avatar_upload_retries_total is not registered unless InitRegistry() runs in TestMain.',
        log: '--- FAIL: TestAvatarRetries (0.01s)\n    registry_test.go:42: metric "avatar_upload_retries_total" not found in default gatherer',
      },
    ],
  },
]

const contextSubagents: SampleSubagent[] = [
  {
    id: 'sub-ctx-code',
    role: 'worker',
    title: 'Inspect context threshold logic',
    brief: 'Read internal/session/context.go and internal/session/summary.go to extract the exact threshold percentages and preserved tail count.',
    status: 'done',
    model: 'Haiku 5.5',
    tokens: 5340,
    elapsed: '8s',
    summary: 'Pre-turn summary triggers at 80% of limit; mid-turn tool masking triggers at 95%; last 6 messages are always kept verbatim.',
    blocks: [
      { type: 'work', label: 'Read 2 files', steps: ['internal/session/context.go', 'internal/session/summary.go'] },
      { type: 'text', from: 'assistant', text: 'Confirmed: `NeedsSummary()` checks `Used() > Limit()*8/10`, mid-turn masking triggers at `95%`, and `keepTail = 6`.' },
    ],
  },
  {
    id: 'sub-ctx-docs',
    role: 'worker',
    title: 'Cross-check architecture docs',
    brief: 'Verify docs/architecture.md matches the implementation in internal/session/.',
    status: 'done',
    model: 'Haiku 5.5',
    tokens: 3190,
    elapsed: '6s',
    summary: 'Architecture docs match the 80%/95% thresholds and 6-message tail.',
    blocks: [
      { type: 'work', label: 'Read 1 file', steps: ['docs/architecture.md'] },
      { type: 'text', from: 'assistant', text: 'No drift found between `docs/architecture.md` and `internal/session/context.go`.' },
    ],
  },
]

const samples: Sample[] = [
  {
    id: 'crumble',
    title: 'Crumble',
    kind: 'assistant',
    assistantId: 'crumble',
    status: 'idle',
    queue: [],
    question: {
      title: 'What should happen to the 3 missing avatars?',
      options: [
        { label: 'Use the default avatar', recommended: true, reason: 'Nobody has to do anything, and it can be replaced later.' },
        { label: 'Ask those members to upload again' },
        { label: 'Leave them empty' },
      ],
    },
    blocks: [
      { type: 'time', label: 'Yesterday 17:40' },
      { type: 'text', from: 'you', text: 'Can you clear out old worktrees before the weekend?' },
      { type: 'text', from: 'assistant', text: "Done. I removed 6 and kept 2, because they still have changes you haven't committed." },
      { type: 'text', from: 'you', text: 'Good call, leave those' },
      { type: 'time', label: 'Today 08:12' },
      { type: 'text', from: 'you', text: 'How did the nightly upload check go?' },
      { type: 'work', label: 'Worked for 1m 12s', steps: ['Read the upload log', 'Restored 11 avatars from their originals', 'Opened each one to check it loads'] },
      { type: 'text', from: 'assistant', text: 'Mostly fine. 14 avatars failed to upload, and I restored **11** of them from their original files. The other **3** originals are gone.' },
      { type: 'text', from: 'assistant', text: 'The upload gives up after a single slow response, so I started a coding session to make it retry.' },
      { type: 'session', chatId: 'retry' },
    ],
  },
  {
    id: 'johannes',
    title: 'Johannes',
    kind: 'assistant',
    assistantId: 'johannes',
    status: 'running',
    preview: 'Checking the release notes',
    queue: [],
    blocks: [
      { type: 'time', label: 'Today 08:08' },
      { type: 'text', from: 'you', text: 'Are the release notes ready to publish?' },
      { type: 'text', from: 'assistant', text: "Almost. I'm checking every entry against the merged changes first." },
      { type: 'work', current: true, label: 'Release checks', steps: ['Read CHANGELOG.md', 'Compared release notes with merged changes'] },
    ],
  },
  {
    id: 'retry',
    title: 'Retry slow avatar uploads',
    kind: 'coding',
    projectId: 'callosum',
    startedBy: 'crumble',
    status: 'running',
    queue: [],
    branch: 'fix/avatar-retry',
    diffStat: { added: 42, removed: 6 },
    sideChats: [{ id: 'side-timeout', title: 'Clarify retry timeout budget', preview: 'Keep total retry window under 12s so HTTP callers stay inside their 15s deadline.' }],
    subagents: retrySubagents,
    blocks: [
      { type: 'text', from: 'you', text: 'Avatar uploads give up after one slow response. Make them retry, and add a test that fails without the fix.' },
      { type: 'work', label: 'Read 4 files', steps: ['internal/avatar/upload.go', 'internal/avatar/upload_test.go', 'internal/avatar/client.go', 'internal/retry/wait.go'] },
      { type: 'delegation', label: 'Delegated caller audit and metrics check', subagentIds: ['sub-audit', 'sub-metrics'] },
      { type: 'text', from: 'assistant', text: "`Upload` returns on the first error, whatever it is. I'll retry timeouts only, so a rejected file still fails right away. I delegated the retry implementation, backoff jitter, and timeout test in parallel." },
      { type: 'delegation', label: 'Delegated retry implementation', subagentIds: ['sub-retry-lead', 'sub-backoff', 'sub-tests'] },
      { type: 'diff', patch: uploadPatch },
      { type: 'text', from: 'assistant', text: "The new test failed before this change, as it should. Now I'm running it with the fix." },
      { type: 'command', command: 'go test ./internal/avatar', status: 'running', note: '' },
    ],
  },
  {
    id: 'context',
    title: 'Context window limits',
    kind: 'coding',
    projectId: 'callosum',
    status: 'idle',
    queue: [],
    branch: 'main',
    diffStat: { added: 0, removed: 0 },
    subagents: contextSubagents,
    blocks: [
      { type: 'text', from: 'you', text: 'How do we decide when to summarize a long conversation?' },
      { type: 'delegation', label: 'Delegated codebase & docs check', subagentIds: ['sub-ctx-code', 'sub-ctx-docs'] },
      { type: 'work', label: 'Read 3 files', steps: ['internal/session/context.go', 'internal/session/summary.go', 'docs/architecture.md'] },
      {
        type: 'text',
        from: 'assistant',
        text: `There are two checks, and the first one to trigger wins:

| Check | Limit | What happens |
| --- | --- | --- |
| Before a turn | 80% full | Older messages are summarized |
| During a turn | 95% full | Tool output is shortened first |

The check itself is small:

\`\`\`go
func (c *Context) NeedsSummary() bool {
	return c.Used() > c.Limit()*8/10
}
\`\`\`

Your last **6 messages** always stay as they were written.`,
      },
    ],
  },
  {
    id: 'queue',
    title: 'Queue order after a stop',
    kind: 'coding',
    projectId: 'callosum',
    status: 'failed',
    queue: ['Then update the changelog'],
    blocks: [
      { type: 'text', from: 'you', text: 'Hold queued messages when a run fails or is stopped.' },
      { type: 'work', label: 'Read 2 files', steps: ['internal/queue/queue.go', 'PRODUCT.md'] },
      { type: 'text', from: 'assistant', text: 'The queue moves on after every run. I changed it to wait unless the run succeeded.' },
      { type: 'diff', patch: queuePatch },
      { type: 'command', command: 'go test ./internal/queue', status: 'unfinished', note: 'Not finished' },
      {
        type: 'failure',
        title: "The run stopped because Claude didn't respond",
        detail: "The change to queue.go is saved. The test didn't finish, so the fix isn't confirmed yet.",
        log: 'No response from the model for 120 seconds.\nThe run was ended and nothing was retried.',
      },
    ],
  },
  ...['SDK review', 'Draft release notes', 'Smaller Docker image', 'Rename the config file'].map((title, index): Sample => ({
    id: `more-${index}`,
    title,
    kind: 'coding',
    projectId: 'callosum',
    status: 'idle',
    queue: [],
    blocks: [
      { type: 'text', from: 'you', text: title },
      { type: 'text', from: 'assistant', text: 'This is done and merged. Nothing is left open here.' },
    ],
  })),
  {
    id: 'backup',
    title: 'Nightly backups',
    kind: 'coding',
    projectId: 'homelab',
    status: 'idle',
    queue: [],
    blocks: [
      { type: 'text', from: 'you', text: 'Did the backup run last night?' },
      { type: 'text', from: 'assistant', text: 'Yes, at 03:00. It took 4 minutes and the restore test passed.' },
    ],
  },
  {
    id: 'move',
    title: 'Move to the new machine',
    kind: 'coding',
    projectId: 'homelab',
    status: 'idle',
    queue: [],
    blocks: longChat,
  },
  {
    id: 'names',
    title: 'Names for the assistants',
    kind: 'plain',
    status: 'idle',
    queue: [],
    blocks: [
      { type: 'text', from: 'you', text: 'I need a few short names for an assistant that writes release notes.' },
      { type: 'text', from: 'assistant', text: 'Some that are easy to say and hard to confuse:\n\n- **Johannes**, after the printer\n- **Quill**\n- **Margo**' },
    ],
  },
]

export const pageSize = 60

export const initialChats: Chat[] = samples.map(chat => {
  const blocks = chat.blocks.map((block, index): Block => ({ ...block, id: `${chat.id}-${index}` }))
  const subagents = chat.subagents?.map((sub): Subagent => ({
    ...sub,
    blocks: sub.blocks.map((block, index): Block => ({ ...block, id: `${sub.id}-${index}` })),
  }))
  return { ...chat, blocks: blocks.slice(-pageSize), older: blocks.slice(0, -pageSize), subagents }
})

export const replies = [
  `I'd keep this small. Two things need to change:

1. Move the check in front of the upload
2. Return the original error, so the log stays useful

\`\`\`go
if err := avatar.Validate(); err != nil {
	return fmt.Errorf("validate avatar: %w", err)
}
\`\`\`

Nothing else depends on it.`,
  'Yes, that works. I checked the two places that use it and neither needs a change.',
  `Here's what I found:

- The setting is read **once**, when the host starts
- Changing it later has no effect until a restart

I can make it reload on its own if you want that.`,
]
