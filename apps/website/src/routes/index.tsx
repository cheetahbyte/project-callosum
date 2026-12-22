import { createFileRoute } from '@tanstack/react-router'
import { Mark } from '../components/Mark'
import { Teaser } from '../components/Teaser'

export const Route = createFileRoute('/')({ component: Soon })

/** Two plain halves. One text size throughout, so nothing has to shout. */
function Soon() {
  return (
    <main className="grid min-h-svh text-[clamp(1.3rem,1.75vw,1.95rem)] leading-[1.34] tracking-[-0.014em] lg:h-svh lg:min-h-[620px] lg:grid-cols-2">
      <div className="flex flex-col justify-between gap-20 px-6 py-6 md:px-10 md:py-9">
        <div className="flex items-center justify-between">
          <span className="flex items-center gap-[.45em]"><Mark className="h-[.78em]" /> Callosum</span>
          <span>Coming soon</span>
        </div>
        <div className="max-w-[25em] space-y-[1em] text-pretty">
          <h1>Callosum isn’t out yet.</h1>
          <p>When it is, you’ll be able to put it in charge of something. Your importer, say. It will watch your commits, work out what went wrong while you sleep, and ask you only when there’s a choice to make.</p>
          <p>It’s one assistant for all your projects. It remembers what you decided and why, and it runs on your own machines.</p>
        </div>
      </div>
      <Teaser />
    </main>
  )
}
