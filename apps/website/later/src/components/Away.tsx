import { useEffect, useState } from 'react'
import { useSeen } from '../lib/hooks'
import { Intro } from './Intro'

const TOTAL = 64
const work = ['read importer.go', 'grep "sql.Open"', 'read pool.go', 'edit importer.go', 'shell go vet ./...', 'edit importer_test.go', 'shell go test ./...', 'read CHANGELOG.md']

/** Spec 0016: the host owns the run. A client that returns replays from its last cursor. */
export function Away() {
  const [ref, seen] = useSeen<HTMLDivElement>(0.3)
  const [host, setHost] = useState(0)
  const [mac, setMac] = useState(0)
  const [open, setOpen] = useState(true)
  const done = host >= TOTAL

  useEffect(() => {
    if (!seen || done) return
    const t = setInterval(() => setHost((n) => Math.min(TOTAL, n + 1)), 420)
    return () => clearInterval(t)
  }, [seen, done])
  useEffect(() => {
    if (!open || mac >= host) return
    const t = setTimeout(() => setMac((n) => n + 1), host - mac > 1 ? 45 : 0)
    return () => clearTimeout(t)
  }, [open, mac, host])

  const missed = host - mac
  const shown = Math.ceil((mac / TOTAL) * work.length)
  const status = !open
    ? done ? 'It finished while you were away.' : 'Your Mac is asleep. The host isn’t.'
    : missed > 1 ? 'Catching up on what you missed.' : mac >= TOTAL ? 'Finished, and you have all of it.' : 'In sync.'

  return (
    <section id="away" className="dark overflow-clip bg-along text-white">
      <div ref={ref} className="wrap py-28 md:py-40">
        <div className="grid items-center gap-14 lg:grid-cols-[1fr_1.1fr]">
          <div>
            <Intro title="Close the laptop." className="text-white/85">Work on a host carries on without you. Open it again and you’re caught up.</Intro>
            <div className="mt-8 flex flex-wrap gap-3">
              <button className="btn bg-white text-ink hover:bg-white/90" onClick={() => setOpen(!open)}>{open ? 'Close the laptop' : 'Open it again'}</button>
              {done && open && missed === 0 && <button className="btn shadow-[inset_0_0_0_1.5px_rgb(255_255_255/.45)] hover:bg-white/10" onClick={() => { setHost(0); setMac(0) }}>Start another run</button>}
            </div>
          </div>

          <div aria-hidden onClick={() => setOpen(!open)} className="relative mx-auto w-full max-w-[540px] cursor-pointer [perspective-origin:50%_95%] [perspective:1300px]">
            <div className="mx-auto w-[84%] origin-bottom rounded-t-[18px] bg-ink p-2.5 pb-3 transition-transform duration-700 ease-out motion-reduce:transition-none" style={{ transform: open ? 'rotateX(0deg)' : 'rotateX(-90deg)' }}>
              <div className="aspect-[16/10] overflow-clip rounded-[8px] bg-raised p-[5%] text-ink">
                <p className="text-[15px] font-semibold text-along">Importer fix</p>
                <ul className="mt-2 text-[clamp(12px,1.5vw,15px)] leading-[1.75]">
                  {work.slice(0, shown).slice(-7).map((w) => {
                    const [tool, ...rest] = w.split(' ')
                    return <li key={w} className="truncate"><b className="font-semibold">{tool}</b> {rest.join(' ')}</li>
                  })}
                </ul>
              </div>
            </div>
            <div className={`absolute inset-x-0 bottom-4 h-2 rounded-t-[8px] bg-ink transition-opacity duration-150 ${open ? 'opacity-0' : 'opacity-100 delay-500'}`} />
            <div className="relative h-4 rounded-t-[3px] rounded-b-[14px] bg-[#c9cfda]"><div className="mx-auto h-1.5 w-[17%] rounded-b-md bg-[#9aa3b3]" /></div>
          </div>
        </div>

        <div className="mt-16 grid gap-5">
          <Lane name="Host" upTo={host} head={host} />
          <Lane name="Your Mac" upTo={mac} head={host} />
        </div>
        <p aria-live="polite" className="mt-8 text-[clamp(1.25rem,2vw,1.6rem)] leading-snug">{status}</p>
      </div>
    </section>
  )
}

function Lane({ name, upTo, head }: { name: string; upTo: number; head: number }) {
  return (
    <div className="grid items-center gap-x-6 gap-y-2 sm:grid-cols-[5.5rem_1fr_6.5rem]">
      <span className="font-semibold">{name}</span>
      <div aria-hidden className="grid h-3 gap-[2px] max-sm:order-3 sm:gap-[3px]" style={{ gridTemplateColumns: `repeat(${TOTAL}, 1fr)` }}>
        {Array.from({ length: TOTAL }, (_, i) => (
          <i key={i} className={`rounded-[2px] transition-[background-color] duration-150 ${i < upTo ? 'bg-white' : i < head ? 'bg-[#ffb13d]' : 'bg-white/18'}`} />
        ))}
      </div>
      <span className="tabular-nums text-white/85 sm:text-right">{head > upTo + 1 ? `${head - upTo} behind` : `${upTo} events`}</span>
    </div>
  )
}
