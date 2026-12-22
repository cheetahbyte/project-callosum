import { Mark } from './Mark'
import { Tract } from './Tract'

export function Hero() {
  return (
    <header className="relative overflow-clip">
      <div className="relative landscape:h-[max(100svh,600px)] portrait:h-[76svh]">
        <Tract className="mask-b-from-85%" />
        <nav aria-label="Main" className="relative z-10 flex items-center justify-between px-6 pt-5 md:px-10">
          <a href="/" className="flex min-h-11 items-center gap-2.5 text-[19px] font-semibold tracking-tight"><Mark className="h-5" /> Callosum</a>
          <a href="#start" className="flex min-h-11 items-center font-medium hover:text-across">Get started</a>
        </nav>
        <h1 className="pointer-events-none absolute inset-0 text-[clamp(2.9rem,6.5vw,6.6rem)] leading-[.93] tracking-[-0.045em] landscape:flex landscape:items-center landscape:justify-between landscape:px-[4.5vw]">
          <span className="absolute inset-x-0 top-[15%] text-center landscape:static landscape:text-left">You keep<br />talking.</span>{' '}
          <span className="absolute inset-x-0 bottom-[9%] text-center landscape:static landscape:text-right">It keeps<br />working.</span>
        </h1>
      </div>
      <div className="px-6 text-center landscape:absolute landscape:inset-x-0 landscape:bottom-[max(5vh,24px)] landscape:mx-auto landscape:w-[30vw] landscape:px-0">
        <p className="text-[clamp(1.05rem,1.4vw,1.25rem)] leading-snug">Agents on your own machines.</p>
        <a href="#talk" className="btn btn-across mt-5">Interrupt one</a>
      </div>
    </header>
  )
}
