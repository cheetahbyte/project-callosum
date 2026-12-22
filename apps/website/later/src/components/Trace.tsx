import { useState } from 'react'
import { Intro } from './Intro'

type Kind = 'ask' | 'run' | 'file'
interface Node { id: string; name: string; note: string }

const asks: Node[] = [
  { id: 'a1', name: 'Add retries to the uploader', note: 'You, Monday' },
  { id: 'a2', name: 'Check each new commit', note: 'Ada’s responsibility' },
  { id: 'a3', name: 'Move settings into a file', note: 'You, Tuesday' },
]
const runs: Node[] = [
  { id: 'r1', name: 'Agent run', note: '9 calls, completed' },
  { id: 'r2', name: 'Delegated check', note: 'Started by the run above' },
  { id: 'r3', name: 'Ada’s check', note: '4 calls, completed' },
  { id: 'r4', name: 'Agent run', note: '12 calls, interrupted' },
]
const files: Node[] = [
  { id: 'f1', name: 'upload.go', note: 'Changed by 2 runs' },
  { id: 'f2', name: 'retry.go', note: 'Created' },
  { id: 'f3', name: 'retry_test.go', note: 'Created' },
  { id: 'f4', name: 'config.go', note: 'Changed' },
  { id: 'f5', name: 'main.go', note: 'Changed' },
]
const toRun = [['a1', 'r1'], ['a1', 'r2'], ['a2', 'r3'], ['a3', 'r4']]
const toFile = [['r1', 'f1'], ['r1', 'f2'], ['r2', 'f3'], ['r3', 'f1'], ['r4', 'f4'], ['r4', 'f5']]

const story: Record<string, string> = {
  a1: 'You asked once. Two runs changed three files.',
  a2: 'Ada checks new commits by herself. This time she changed upload.go.',
  a3: 'Two files changed before this run was interrupted.',
  r1: 'You started this one. It changed two files.',
  r2: 'The first agent handed this check to a second one.',
  r3: 'Nobody typed a prompt. Ada started this herself.',
  r4: 'Interrupted, but both changes are on record.',
  f1: 'Changed twice: once because you asked, once by Ada.',
  f2: 'Created by the run you started on Monday.',
  f3: 'Written by a second agent, for your request on Monday.',
  f4: 'Changed on Tuesday, before the run was interrupted.',
  f5: 'Changed on Tuesday, before the run was interrupted.',
}

/** Follow links outward only: a file leads back to its causes, a request forward to its effects. */
function connected(id: string) {
  const on = new Set([id])
  if (id[0] !== 'a') for (const [r, f] of toFile) if (f === id) on.add(r)
  if (id[0] !== 'a') for (const [a, r] of toRun) if (on.has(r)) on.add(a)
  if (id[0] === 'a') for (const [a, r] of toRun) if (a === id) on.add(r)
  if (id[0] !== 'f') for (const [r, f] of toFile) if (on.has(r)) on.add(f)
  return on
}

const y = (list: Node[], id: string) => ((list.findIndex((n) => n.id === id) + 0.5) / list.length) * 100

function Strands({ links, from, to, on, tone }: { links: string[][]; from: Node[]; to: Node[]; on: Set<string>; tone: [string, string] }) {
  const id = `g-${tone.join('-')}`
  return (
    <svg viewBox="0 0 100 100" preserveAspectRatio="none" className="hidden size-full md:block" aria-hidden>
      <defs><linearGradient id={id} gradientUnits="userSpaceOnUse" x1="0" x2="100"><stop stopColor={`var(--color-${tone[0]})`} /><stop offset="1" stopColor={`var(--color-${tone[1]})`} /></linearGradient></defs>
      {links.map(([a, b]) => {
        const lit = on.has(a) && on.has(b)
        return (
          <g key={a + b} className="transition-opacity duration-200" style={{ opacity: lit ? 0.85 : 0.13 }}>
            {Array.from({ length: 11 }, (_, i) => {
              const k = i - 5
              const [p, q] = [y(from, a) + k * 0.75, y(to, b) + k * 0.62]
              return <path key={i} d={`M0 ${p} C${46 + k * 1.5} ${p} ${54 + k * 1.5} ${q} 100 ${q}`} fill="none" stroke={`url(#${id})`} strokeWidth="1.1" vectorEffect="non-scaling-stroke" />
            })}
          </g>
        )
      })}
    </svg>
  )
}

export function Trace() {
  const [picked, pick] = useState('f1')
  const on = connected(picked)
  const column = (title: string, list: Node[], kind: Kind) => (
    <div className="flex flex-col">
      <h3 className={`pb-3 text-[15px] font-semibold md:h-10 ${{ ask: 'text-across', run: 'text-along', file: 'text-back' }[kind]}`}>{title}</h3>
      <ul className="grid flex-1 auto-rows-fr gap-1">
        {list.map((n) => (
          <li key={n.id} className="flex items-center">
            <button
              aria-pressed={picked === n.id}
              onClick={() => pick(n.id)}
              className={`w-full rounded-2xl px-4 py-2.5 text-left leading-snug transition-[background-color,opacity] duration-150 ${picked === n.id ? 'bg-ink text-white' : on.has(n.id) ? 'bg-white' : 'opacity-55 hover:bg-white hover:opacity-100'}`}
            >
              <span className="block font-semibold">{n.name}</span>
              <span className={`text-[14.5px] ${picked === n.id ? 'text-white/70' : 'text-soft'}`}>{n.note}</span>
            </button>
          </li>
        ))}
      </ul>
    </div>
  )

  return (
    <section id="trace" className="wrap py-28 md:py-40">
      <Intro title="Pick a file. See why.">Every change leads back to the run that made it, and to whoever asked.</Intro>
      <div className="mt-10 grid gap-8 md:h-[390px] md:grid-cols-[1.25fr_.8fr_1.1fr_.8fr_1fr] md:gap-0">
        {column('What was asked', asks, 'ask')}
        <div className="hidden pt-10 md:block"><Strands links={toRun} from={asks} to={runs} on={on} tone={['across', 'along']} /></div>
        {column('What ran', runs, 'run')}
        <div className="hidden pt-10 md:block"><Strands links={toFile} from={runs} to={files} on={on} tone={['along', 'back']} /></div>
        {column('What changed', files, 'file')}
      </div>
      <p aria-live="polite" className="mt-8 min-h-[3em] text-[clamp(1.25rem,2vw,1.6rem)] leading-snug">{story[picked]}</p>
    </section>
  )
}
