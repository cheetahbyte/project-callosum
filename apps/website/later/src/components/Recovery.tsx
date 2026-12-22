import { useState } from 'react'
import { Intro } from './Intro'
import { Glyph } from './Mark'

const ops = [
  { tool: 'edit', from: 20, to: 38 },
  { tool: 'shell', from: 42, to: 70 },
  { tool: 'write', from: 74, to: 90 },
]
const PROMPT = 4, REPLY = 14, END = 96
const tint = { confirmed: 'text-[#5fe0a4]', unknown: 'text-[#ffb13d]', 'not started': 'text-white/60' }

export function Recovery() {
  const [cut, setCut] = useState(57)
  const stateOf = (o: (typeof ops)[number]) => (cut < o.from ? 'not started' : cut < o.to ? 'unknown' : 'confirmed')
  const unsure = ops.find((o) => stateOf(o) === 'unknown')
  const summary =
    cut < PROMPT ? 'Nothing was saved, and nothing was sent.'
    : cut < REPLY ? 'Your prompt is safe. No tool had been called.'
    : cut >= END ? 'The run had already finished. Nothing is lost.'
    : unsure ? `The ${unsure.tool} call may have happened. Callosum says so, and never retries it by itself.`
    : 'Every step is accounted for. Nothing reruns by itself.'

  return (
    <section id="recovery" className="dark bg-ink text-white">
      <div className="wrap py-28 md:py-40">
        <Intro title="Kill it anywhere." className="text-white/70">Drag the red line to crash a run. You’ll always know what it did.</Intro>

        <div className="relative mt-16 h-[216px] select-none">
          <div className="absolute inset-x-[22px] inset-y-0">
            {ops.map((o, i) => {
              const ran = Math.max(0, Math.min(1, (cut - o.from) / (o.to - o.from)))
              return (
                <div key={o.tool} className="absolute h-14 overflow-clip rounded-xl bg-white/10" style={{ left: `${o.from}%`, width: `${o.to - o.from}%`, top: `${i * 76 + 4}px` }}>
                  <div className="h-full origin-left bg-[#4a72ff]" style={{ transform: `scaleX(${ran})` }} />
                  <span className="absolute inset-0 flex items-center px-1.5 text-[15px] font-semibold sm:px-4 sm:text-[17px]">{o.tool}</span>
                </div>
              )
            })}
          </div>
          <input type="range" className="cut" min={0} max={100} step={0.5} value={cut} onChange={(e) => setCut(+e.target.value)} aria-label="Moment the run crashes" aria-valuetext={cut < REPLY ? summary : ops.map((o) => `${o.tool} ${stateOf(o)}`).join(', ')} />
        </div>

        <ul className="mt-12 grid gap-4 sm:grid-cols-3">
          {ops.map((o) => {
            const state = stateOf(o)
            return (
              <li key={o.tool} className="flex items-center gap-3 text-[18px]">
                <Glyph state={state} className={tint[state]} />
                <span className="font-semibold">{o.tool}</span>
                <span className={tint[state]}>{state}</span>
              </li>
            )
          })}
        </ul>
        <p className="mt-8 min-h-[3em] text-[clamp(1.25rem,2vw,1.6rem)] leading-snug">{summary}</p>
      </div>
    </section>
  )
}
