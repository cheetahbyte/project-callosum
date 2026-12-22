import { useEffect, useRef, useState } from 'react'
import { useSeen } from '../lib/hooks'
import { suggestions, useRun, type Message } from '../lib/run'
import { Intro } from './Intro'
import { Glyph } from './Mark'

const strands = Array.from({ length: 15 }, (_, i) => {
  const k = (i - 7) / 7
  return `M0 ${250 + k * 235} C70 ${250 + k * 150} 50 ${250 + k * 26} 80 ${250 + k * 26} S90 ${250 + k * 150} 160 ${250 + k * 235}`
})

function useStick<T extends HTMLElement>(dep: unknown) {
  const ref = useRef<T>(null)
  useEffect(() => { ref.current?.scrollTo({ top: ref.current.scrollHeight, behavior: 'smooth' }) }, [dep])
  return ref
}

type Mode = 'ask' | 'steer'

export function Talk() {
  const [ref, seen] = useSeen<HTMLDivElement>(0.3)
  const run = useRun(seen)
  const chat = useStick<HTMLOListElement>(run.messages)
  const log = useStick<HTMLOListElement>(run.rows)
  const [mode, setMode] = useState<Mode>('ask')
  const [draft, setDraft] = useState(suggestions.ask[0])
  const sent = useRef({ ask: 0, steer: 0 })
  const live = run.started && !run.done

  const choose = (m: Mode) => { setMode(m); setDraft(suggestions[m][sent.current[m]] ?? '') }
  const send = (e: React.FormEvent) => {
    e.preventDefault()
    const text = draft.trim()
    if (!live || !text) return
    if (mode === 'ask') void run.ask(text)
    else run.steer(text)
    sent.current[mode]++
    setDraft(suggestions[mode][sent.current[mode]] ?? '')
  }
  const again = () => { sent.current = { ask: 0, steer: 0 }; choose('ask'); void run.play() }

  // Requests to the model aren't worth a row each; show only that it's thinking now.
  const rows = run.rows.filter((r, i) => r.kind !== 'request' || (r.state === 'running' && i === run.rows.length - 1))

  return (
    <section id="talk" className="wrap py-28 md:py-40">
      <Intro title="Go on, interrupt it.">Ask, and the work carries on. Steer, and it changes course.</Intro>

      <div ref={ref} className="mt-14 grid md:grid-cols-[1fr_150px_1fr] md:gap-5">
        <div className="flex h-[400px] flex-col md:h-[480px]">
          <ol ref={chat} aria-live="polite" aria-label="Conversation" tabIndex={0} className="flex flex-1 flex-col gap-3 overflow-y-auto pb-5">
            {run.messages.map((m) => <Bubble key={m.id} m={m} />)}
          </ol>
          {run.done ? (
            <button className="btn btn-ink h-14 rounded-full" onClick={again}>Run it again</button>
          ) : (
            <form onSubmit={send} className="flex h-14 items-center gap-1 rounded-full bg-white p-1.5 shadow-[0_0_0_1px_rgb(20_22_27/.08)] focus-within:shadow-[0_0_0_2px_var(--color-ink)]">
              <div role="radiogroup" aria-label="What to send" className="flex shrink-0">
                {(['ask', 'steer'] as const).map((m) => (
                  <label key={m} className="cursor-pointer">
                    <input type="radio" name="mode" className="peer sr-only" checked={mode === m} onChange={() => choose(m)} />
                    <span className={`flex h-11 items-center rounded-full px-3.5 text-[15.5px] font-semibold capitalize peer-focus-visible:outline-2 peer-focus-visible:outline-along ${mode !== m ? 'text-soft' : m === 'steer' ? 'bg-across text-white' : 'bg-ink text-white'}`}>{m}</span>
                  </label>
                ))}
              </div>
              <input value={draft} onChange={(e) => setDraft(e.target.value)} maxLength={90} aria-label="Message" placeholder={mode === 'ask' ? 'Ask anything' : 'Change the plan'} className="h-11 min-w-0 flex-1 bg-transparent px-2.5 text-[16px] outline-none" />
              <button disabled={!live || !draft.trim()} aria-label="Send" className="btn btn-ink size-11 shrink-0 p-0!">
                <svg viewBox="0 0 16 16" className="size-4" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d="M8 13.5v-11M3.5 7 8 2.5 12.5 7" /></svg>
              </button>
            </form>
          )}
        </div>

        <svg viewBox="0 0 160 500" preserveAspectRatio="none" className="hidden h-[480px] w-full overflow-visible md:block" aria-hidden>
          {strands.map((d) => <path key={d} d={d} fill="none" stroke="var(--color-across)" strokeOpacity=".45" vectorEffect="non-scaling-stroke" />)}
          {run.crossing.map((c) => (
            <circle key={c.id} r="6" fill="var(--color-across)" className={`cross ${c.back ? 'cross-back' : ''}`} style={{ offsetPath: `path('${strands[(c.id * 5) % 15]}')` }} onAnimationEnd={(e) => { e.currentTarget.style.opacity = '0' }} />
          ))}
        </svg>

        <ol ref={log} aria-label="Run activity" tabIndex={0} className="h-[300px] overflow-y-auto max-md:mt-8 max-md:border-t max-md:border-line max-md:pt-5 md:h-[480px]">
          {rows.map((r) => (
            <li key={r.id} className={`enter flex items-center gap-4 py-2.5 text-[18px] ${r.kind === 'note' ? 'font-medium text-across' : ''}`}>
              {r.kind === 'note' ? <span className="grid w-4 place-items-center"><span className="size-2 rotate-45 bg-across" /></span> : <Glyph state={r.state!} className={r.kind === 'call' && r.state !== 'not started' ? 'text-along' : 'text-soft'} />}
              {r.tool && <span className="w-12 shrink-0 font-semibold">{r.tool}</span>}
              <span className={`min-w-0 truncate ${r.kind === 'request' ? 'text-soft' : ''}`}>{r.kind === 'request' ? 'Thinking' : r.target}</span>
              {r.state === 'not started' && <span className="ml-auto shrink-0 text-[15px] text-soft">not started</span>}
            </li>
          ))}
          {run.done && <li className="enter py-2.5 text-[18px] font-semibold text-along">Done</li>}
        </ol>
      </div>
      <p className="mt-6 text-[15px] text-soft">A scripted demo. No model is running.</p>
    </section>
  )
}

function Bubble({ m }: { m: Message }) {
  const mine = m.from === 'you'
  const tone = m.kind === 'steer' ? 'bg-across text-white' : mine ? 'bg-ink text-white' : 'bg-white'
  return (
    <li className={`enter max-w-[86%] ${mine ? 'self-end' : 'self-start'}`}>
      <p className={`rounded-[20px] px-4 py-2.5 leading-snug [overflow-wrap:anywhere] ${tone}`}>{m.text}</p>
      {m.state && <p className="mt-1 px-1 text-right text-[14px] text-soft">{m.state === 'pending' ? 'Waiting for the current step' : 'Delivered'}</p>}
    </li>
  )
}
