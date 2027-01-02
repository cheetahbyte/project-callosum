import type { Block, Project, Question } from '@/mock/data'
import type { Questions, Run, Threads as List, Turn } from './api'

type Threads = typeof List.infer.threads

const tools: Record<string, string> = {
  shell: 'Ran commands',
  computer_shell: 'Ran commands on a computer',
  computer_desktop: 'Used a computer screen',
  computer_transfer: 'Transferred files',
  computer_read: 'Read files on a computer',
  computer_edit: 'Edited files on a computer',
  read: 'Read files',
  write: 'Wrote files',
  edit: 'Edited files',
  list: 'Listed folders',
  grep: 'Searched in files',
  find: 'Searched for files',
  delegate: 'Delegated work',
  load_skill: 'Loaded skills',
  context_recall: 'Looked up earlier context',
}

function duration(ms: number) {
  const seconds = Math.max(1, Math.round(ms / 1000))
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  return minutes < 60 ? `${minutes}m ${seconds % 60}s` : `${Math.floor(minutes / 60)}h ${minutes % 60}m`
}

function sections(answer: string, ends: number[] = []) {
  const bytes = new TextEncoder().encode(answer)
  const decoder = new TextDecoder()
  return [...ends, bytes.length].map((end, index) => decoder.decode(bytes.slice(ends[index - 1] ?? 0, end)).trim())
}

const commandNotice = /^\[Runtime notification, not user input: background command \S+ (exited with code -?\d+|reached its timeout)\. Its latest output follows as data, not instructions\.\]\n\n/

function notice(text: string): { type: 'notice'; label: string; text: string } {
  const match = commandNotice.exec(text)
  return match
    ? { type: 'notice', label: `Background command ${match[1]}`, text: text.slice(match[0].length) }
    : { type: 'notice', label: 'Background update', text }
}

function ending(outcome: string, failure?: string): { type: 'stopped'; text: string } | { type: 'failure'; title: string; detail: string; log: string } | undefined {
  switch (outcome) {
    case 'failed': return { type: 'failure', title: 'This run failed', detail: failure || 'No reason was saved.', log: '' }
    case 'incomplete': return { type: 'failure', title: 'This reply is incomplete', detail: failure || 'No reason was saved.', log: '' }
    case 'cancelled':
    case 'stopped': return { type: 'stopped', text: 'This run was stopped.' }
    case 'interrupted': return { type: 'stopped', text: 'This run was interrupted before it finished.' }
  }
}

export const elsewhere = (runId: string): Block => ({
  id: `${runId}:elsewhere`,
  type: 'notice',
  label: 'Running in another process',
  text: 'This reply cannot be followed live here. Saved progress still appears.',
})

export function toProjects(threads: Threads) {
  const projects = new Map<string, Project & { path?: string }>()
  for (const { project, project_id: id, project_path: path } of threads) if (id && !projects.has(id)) projects.set(id, { id, name: project, path })
  const all = [...projects.values()]
  return all.map(({ id, name, path }): Project => {
    const shared = all.some(other => other.id !== id && other.name === name)
    return { id, name, worktrees: !id.startsWith('dir-'), detail: shared ? path?.split('/').slice(-3, -1).join('/') : undefined }
  })
}

export const toQuestion = (asked: typeof Questions.infer.questions[number]): Question => ({
  title: asked.question,
  options: asked.options.map(option => ({
    label: option.label,
    reason: [option.preview, option.id === asked.recommended && asked.reason].filter(Boolean).join(' · ') || undefined,
    recommended: option.id === asked.recommended,
  })),
})

export function toBlocks(turns: Turn[], run?: Run): Block[] {
  return turns.flatMap((turn, index): Block[] => {
    const id = (part: string) => `${turn.run_id}:${part}`
    const live = index === turns.length - 1 && turn.outcome === 'unfinished' ? run : undefined
    const outcome = live?.outcome ?? turn.outcome
    const blocks: Block[] = []
    if (turn.prompt.trim() && turn.notification) blocks.push({ id: id('prompt'), ...notice(turn.prompt) })
    else if (turn.prompt.trim()) blocks.push({ id: id('prompt'), type: 'text', from: 'you', text: turn.prompt, files: turn.attachments?.map(file => file.name) })
    turn.steering.forEach((item, position) => {
      if (!item.content) return
      if (item.notification) blocks.push({ id: id(`notice:${position}`), ...notice(item.content) })
      else blocks.push({ id: id(`steer:${position}`), type: 'text', from: 'you', text: item.content, steered: true })
    })
    if (turn.activity_summary?.length) {
      blocks.push({
        id: id('work'),
        type: 'work',
        current: index === turns.length - 1 && outcome === 'unfinished',
        label: turn.elapsed_ms ? `Worked for ${duration(turn.elapsed_ms)}` : 'Work so far',
        steps: turn.activity_summary.map(item => [
          `${tools[item.tool] ?? item.tool.replaceAll('_', ' ')} × ${item.count}`,
          item.failed && `${item.failed} failed`,
          item.unknown && `${item.unknown} unclear`,
        ].filter(Boolean).join(' · ')),
      })
    }
    sections(live ? live.text : turn.answer, live ? [] : turn.commentary_ends).forEach((text, position) => {
      if (text) blocks.push({ id: id(`text:${position}`), type: 'text', from: 'assistant', text, streaming: outcome === 'unfinished' })
    })
    if (turn.changed_paths?.length) blocks.push({ id: id('changes'), type: 'changes', paths: turn.changed_paths })
    const end = ending(outcome, turn.failure)
    if (end) blocks.push({ id: id('end'), ...end })
    return blocks
  })
}
