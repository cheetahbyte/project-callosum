import { useCallback, useEffect, useRef, useState } from 'react'
import { Bundle } from './Bundle'

interface Moment { when: string; you?: string; it: string }

/** A week with one assistant, which sometimes speaks first. */
const week: Moment[] = [
  { when: 'Monday, 9:00', you: 'Keep the importer healthy.', it: 'I’ve got it.' },
  { when: 'Monday, 23:40', it: 'Tonight’s commit made the importer twice as slow. I’m finding out why.' },
  { when: 'Tuesday, 8:00', it: 'It opens a connection for every row. Should I batch them, or raise the limit?' },
  { when: 'Tuesday, 8:01', you: 'Batch them. How are the release notes?', it: 'Drafted last night.' },
  { when: 'Friday, 16:00', you: 'Why did importer.go change?', it: 'You chose batching on Tuesday.' },
]
const IDLE_MS = 8000

/** Two halves that aren't connected yet. Holding joins them, and so does waiting. */
export function Teaser() {
  const holding = useRef(false)
  const idle = useRef<ReturnType<typeof setTimeout>>(undefined)
  const line = useRef<HTMLSpanElement>(null)
  const [joined, setJoined] = useState(false)
  const [pair, setPair] = useState(0)
  const [playing, setPlaying] = useState(true)
  const join = useCallback(() => { setJoined(true); setPair(1) }, [])
  const progress = useCallback((p: number) => { line.current?.style.setProperty('scale', `${p} 1`) }, [])

  const hold = () => { clearTimeout(idle.current); holding.current = true }
  const release = useCallback(() => {
    clearTimeout(idle.current)
    holding.current = false
    idle.current = setTimeout(() => { holding.current = true }, IDLE_MS)
  }, [])
  useEffect(() => {
    if (joined) return
    release()
    const ends = ['pointerup', 'pointercancel', 'blur']
    for (const end of ends) addEventListener(end, release)
    return () => { clearTimeout(idle.current); for (const end of ends) removeEventListener(end, release) }
  }, [joined, release])

  const key = (act: () => void) => (e: React.KeyboardEvent) => {
    if (e.key !== ' ' && e.key !== 'Enter') return
    e.preventDefault()
    if (!e.repeat) act()
  }

  return (
    <section aria-label="A week with Callosum" className="relative flex min-h-[600px] flex-col overflow-clip bg-panel select-none" onContextMenu={(e) => e.preventDefault()}>
      <ul className="sr-only">{week.map((m) => <li key={m.when}>{m.when}. {m.you && `You: ${m.you} `}Callosum: {m.it}</li>)}</ul>

      <div className="relative min-h-0 flex-1"><Bundle holding={holding} joined={joined} wave={pair} back={joined && !week[pair - 1].you} onJoin={join} onProgress={progress} /></div>

      <div aria-hidden className="grid shrink-0 px-6 md:px-10">
        <p data-active={pair === 0 || undefined} className={`moment ${pair === 0 ? 'now' : 'gone'}`}><span className="part block">Press and hold to let a week go by.</span></p>
        {week.map((m, n) => (
          <div key={m.when} data-active={n + 1 === pair || undefined} className={`moment ${n + 1 === pair ? 'now' : n + 1 < pair ? 'gone' : ''}`}>
            <p className="part">{m.when}</p>
            {m.you && <p className="part mt-[.6em] grid grid-cols-[5.2em_1fr]"><span className="text-soft">You</span><span className="text-pretty">{m.you}</span></p>}
            <p className="part mt-[.6em] grid grid-cols-[5.2em_1fr]"><span className="text-soft">Callosum</span><span className="text-pretty">{m.it}</span></p>
          </div>
        ))}
      </div>

      <div className="relative mx-6 mt-6 h-11 shrink-0 md:mx-10 md:mt-8">
        {joined ? (
          <div className="flex h-full gap-2">
            {week.map((m, n) => {
              const i = n + 1
              return (
                <button key={m.when} aria-label={m.when} aria-current={i === pair || undefined} onClick={() => { setPair(i); setPlaying(false) }} className="group flex flex-1 items-start rounded-sm">
                  <span className="block h-[2px] w-full overflow-clip bg-ink/12 transition-[background-color] duration-150 group-hover:bg-ink/35">
                    {i === pair && <span className={`block h-full bg-across ${playing ? 'fill' : ''}`} onAnimationEnd={() => setPair(i === week.length ? 1 : i + 1)} />}
                  </span>
                </button>
              )
            })}
          </div>
        ) : (
          <span className="block h-[2px] overflow-clip bg-ink/12"><span ref={line} className="block h-full bg-across" style={{ scale: '0 1' }} /></span>
        )}
      </div>

      {!joined && <button aria-label="Press and hold to let a week go by" onPointerDown={(e) => { if (e.button === 0) hold() }} onKeyDown={key(hold)} onKeyUp={key(release)} onBlur={release} className="absolute inset-0 touch-pan-y -outline-offset-4" />}
    </section>
  )
}
