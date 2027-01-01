import { code } from '@streamdown/code'
import { Streamdown } from 'streamdown'

const plugins = { code }
const controls = { code: { copy: true, download: false }, table: false }

export function Markdown({ text, streaming = false }: { text: string; streaming?: boolean }) {
  return (
    <Streamdown
      className="space-y-3 text-base leading-[1.6] [&_li]:py-0.5"
      plugins={plugins}
      controls={controls}
      animated={{ animation: 'fadeIn', duration: 180 }}
      isAnimating={streaming}
    >
      {text}
    </Streamdown>
  )
}
