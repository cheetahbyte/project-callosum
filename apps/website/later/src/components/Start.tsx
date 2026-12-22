import { useState } from 'react'
import { Intro } from './Intro'
import { Mark } from './Mark'
import { Tract } from './Tract'

const command = 'go build ./cmd/callosum && ./callosum'

export function Start() {
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    await navigator.clipboard.writeText(command)
    setCopied(true)
    setTimeout(() => setCopied(false), 1600)
  }
  return (
    <footer id="start" className="dark relative overflow-clip bg-ink text-white">
      <div className="wrap relative z-10 pt-28 md:pt-40">
        <Intro title="Yours to run." className="text-white/70">One program on your Mac or Linux machine. Agents act as you, with no sandbox and no approval prompts.</Intro>
        <div className="mt-10 flex max-w-[600px] items-center gap-3 rounded-[20px] bg-white/10 p-2 pl-5">
          <code className="min-w-0 flex-1 overflow-x-auto py-2 font-mono text-[14.5px] whitespace-nowrap">{command}</code>
          <button onClick={copy} className="btn min-w-22 shrink-0 rounded-xl bg-white text-ink hover:bg-white/90"><span aria-live="polite">{copied ? 'Copied' : 'Copy'}</span></button>
        </div>
        <p className="mt-4 text-[15px] text-white/70">Needs the repository and a Soma endpoint. Callosum is in private development.</p>
      </div>
      <div className="relative h-[440px] md:h-[560px]"><Tract dark count={900} className="mask-y-from-75%" /></div>
      <div className="wrap relative z-10 flex items-center gap-2.5 pb-8 font-semibold"><Mark className="h-4" /> Callosum</div>
    </footer>
  )
}
