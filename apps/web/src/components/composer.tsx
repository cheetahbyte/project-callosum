import { useLayoutEffect, useRef, useState } from 'react'
import { ArrowUpIcon, StopIcon } from '@/components/icons'
import { ModelPicker } from '@/components/model-picker'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { cn } from '@/lib/utils'
import type { ModelCatalog, ModelChoice } from '@/mock/data'

type Props = {
  value: string
  onChange: (value: string) => void
  onSend: (text: string, queue: boolean) => void
  onStop?: () => void
  placeholder: string
  running?: boolean
  disabled?: boolean
  busy?: boolean
  queues?: boolean
  accent?: string
  catalog: ModelCatalog
  choice: ModelChoice
  onChoose?: (choice: ModelChoice) => void
  autoFocus?: boolean
}

const oneLine = 40

export function Composer({ value, onChange, onSend, onStop, placeholder, running, disabled, busy, queues, accent, autoFocus, catalog, choice, onChoose }: Props) {
  const [tall, setTall] = useState(false)
  const input = useRef<HTMLTextAreaElement>(null)
  const text = value.trim()

  useLayoutEffect(() => {
    if (!value) setTall(false)
    else if (input.current!.offsetHeight > oneLine) setTall(true)
  }, [value])

  const send = (queue: boolean) => {
    if (!text || disabled || busy) return
    onSend(text, queue)
  }

  return (
    <div className="relative">
      <div className={cn('raised flex items-end gap-1 rounded-[28px] border bg-card p-2', tall && 'flex-wrap')}>
        <textarea
          ref={input}
          value={value}
          autoFocus={autoFocus}
          rows={1}
          readOnly={busy}
          aria-label={placeholder}
          placeholder={placeholder}
          onChange={event => onChange(event.currentTarget.value)}
          onKeyDown={event => {
            if (event.key !== 'Enter' || event.shiftKey || event.nativeEvent.isComposing) return
            event.preventDefault()
            send(!!queues && event.altKey)
          }}
          className={cn(
            'block field-sizing-content max-h-60 min-h-10 min-w-0 flex-1 resize-none bg-transparent px-3.5 py-2 text-base leading-6 outline-none placeholder:text-muted-foreground',
            tall && 'basis-full',
          )}
        />
        {onChoose && <ModelPicker catalog={catalog} choice={choice} onChange={onChoose} color={accent} className={tall ? 'mr-auto' : undefined} />}
        {busy ? (
          <Button size="icon" className="ml-auto size-10 rounded-full disabled:bg-accent disabled:text-muted-foreground disabled:opacity-100" aria-label="Please wait" disabled><Spinner /></Button>
        ) : running && !text ? (
          <Button size="icon" className="ml-auto size-10 rounded-full" aria-label="Stop" disabled={disabled} onClick={onStop}><StopIcon /></Button>
        ) : (
          <Button
            size="icon"
            aria-label="Send"
            disabled={!text || disabled}
            onClick={() => send(false)}
            className={cn('ml-auto size-10 rounded-full disabled:bg-accent disabled:text-muted-foreground disabled:opacity-100', accent && 'bg-(--assistant) text-black hover:bg-(--assistant)/85')}
          >
            <ArrowUpIcon className="size-4.5" />
          </Button>
        )}
      </div>
      {running && text && !disabled && queues && (
        <p className="absolute inset-x-0 top-full mt-1.5 hidden text-center text-xs text-muted-foreground sm:block">⏎ adds to this run · ⌥⏎ sends it after</p>
      )}
    </div>
  )
}
