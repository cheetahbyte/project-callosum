import { useEffect, useRef, useState } from 'react'
import { sleep, useSeen } from '../lib/hooks'
import { Avatar, materials, shapes, type Look } from './Avatar'
import { Intro } from './Intro'
import { Glyph } from './Mark'

const colours = [['Violet', '#8b5cf6'], ['Red', '#e5383b'], ['Orange', '#ff8a1f'], ['Green', '#12a36a'], ['Blue', '#2f6bff'], ['Graphite', '#4a5160']] as const

export function Assistants() {
  const [look, setLook] = useState<Look>({ shape: 'nimbus', material: 'fluffy', color: '#8b5cf6' })
  const [ref, seen] = useSeen<HTMLDivElement>(0.4)
  const [beat, setBeat] = useState(0)
  const token = useRef(0)

  const play = async () => {
    const mine = ++token.current
    for (const [n, ms] of [[1, 900], [2, 2600], [3, 1500], [4, 2600], [5, 1300], [6, 3200], [7, 0]]) {
      if (token.current !== mine) return
      setBeat(n)
      await sleep(ms)
    }
  }
  useEffect(() => { if (seen) void play(); return () => { token.current++ } }, [seen])

  // The renderer's `working` rings overrun its canvas on wide shapes, so she only shows dots while writing.
  const state = [1, 3, 5].includes(beat) ? 'thinking' : 'idle'
  const next = () => setLook({ ...look, shape: shapes[(shapes.indexOf(look.shape) + 1) % shapes.length] })
  const reply = 'enter max-w-[85%] self-start rounded-[20px] bg-white px-4 py-2.5 leading-snug'

  return (
    <section id="assistants" className="wrap grid items-center gap-14 pb-28 md:pb-40 lg:grid-cols-2 lg:gap-20">
      <div className="max-lg:order-2">
        <button onClick={next} className="mx-auto block w-[min(100%,480px)] rounded-[48px] transition-[scale] duration-150 ease-out active:scale-[.96]" aria-label={`Change Ada’s shape. Now: ${look.shape === 'nimbus' ? 'cloud' : look.shape}`}>
          <Avatar look={look} state={state} mood={beat === 6 ? 'happy' : 'neutral'} label="" />
        </button>
        <p className="text-center text-soft">Click Ada to change her shape.</p>
        <div role="radiogroup" aria-label="Material" className="mt-4 flex flex-wrap justify-center">
          {materials.map((m) => (
            <label key={m} className="cursor-pointer">
              <input type="radio" name="material" className="peer sr-only" checked={m === look.material} onChange={() => setLook({ ...look, material: m })} />
              <span className="flex min-h-11 items-center rounded-full px-3.5 font-medium text-soft capitalize peer-checked:text-ink peer-checked:underline peer-checked:decoration-2 peer-checked:underline-offset-6 peer-focus-visible:outline-2 peer-focus-visible:outline-along hover:text-ink">{m}</span>
            </label>
          ))}
        </div>
        <div role="radiogroup" aria-label="Colour" className="flex justify-center">
          {colours.map(([name, c]) => (
            <label key={c} className="grid size-11 cursor-pointer place-items-center">
              <input type="radio" name="colour" className="peer sr-only" checked={look.color === c} onChange={() => setLook({ ...look, color: c })} aria-label={name} />
              <span className="size-6 rounded-full outline-offset-3 outline-ink peer-checked:outline-2 peer-focus-visible:outline-3 peer-focus-visible:outline-along" style={{ background: c }} />
            </label>
          ))}
        </div>
      </div>

      <div className="max-lg:contents">
        <Intro title="Meet Ada.">An assistant that remembers you, works across your projects and reports back.</Intro>
        <div ref={ref} className="max-lg:order-3 lg:mt-12">
          <ol aria-live="polite" className="flex min-h-[330px] flex-col gap-3">
            {beat >= 1 && <li className="enter max-w-[85%] self-end rounded-[20px] bg-ink px-4 py-2.5 leading-snug text-white">Draft the release notes, and find out why the importer is slow.</li>}
            {beat >= 2 && <Work project="website" done={beat >= 3} />}
            {beat >= 2 && <Work project="importer" done={beat >= 5} />}
            {beat >= 4 && <li className={reply}>The release notes are ready.</li>}
            {beat >= 6 && <li className={reply}>Found it. The importer opens a new connection for every row.</li>}
          </ol>
          <button className="btn btn-line" disabled={beat > 0 && beat < 6} onClick={() => { setBeat(0); void play() }}>Replay</button>
        </div>
      </div>
    </section>
  )
}

function Work({ project, done }: { project: string; done: boolean }) {
  return (
    <li className="enter flex items-center gap-3 py-1 text-[18px]">
      <Glyph state={done ? 'confirmed' : 'running'} className="text-along" />
      <span className="font-semibold">{project}</span>
      <span className="text-soft">{done ? 'done' : 'working'}</span>
    </li>
  )
}
