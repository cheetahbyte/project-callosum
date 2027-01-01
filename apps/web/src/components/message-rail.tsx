import { Popover } from '@base-ui/react/popover'
import { useLayoutEffect, useRef, useState } from 'react'
import { cn } from '@/lib/utils'

export type Sent = { id: string; text: string; loaded: boolean }

type Props = { messages: Sent[]; active?: string; online: boolean; onJump: (id: string) => void }

const shown = 13

export function MessageRail({ messages, active, online, onJump }: Props) {
  const [open, setOpen] = useState(false)
  const popup = useRef<HTMLDivElement>(null)
  const current = Math.max(0, messages.findIndex(message => message.id === active))
  const first = Math.max(0, Math.min(current - Math.floor(shown / 2), messages.length - shown))

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Trigger
        openOnHover
        delay={80}
        closeDelay={150}
        aria-label="Your messages"
        className="group absolute top-1/2 right-3 z-10 flex w-9 -translate-y-1/2 flex-col items-end rounded-xl px-2 py-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/50 max-lg:hidden"
      >
        {messages.slice(first, first + shown).map(message => (
          <span key={message.id} className="flex h-3 items-center">
            <span className={cn(
              'h-0.5 rounded-full transition-[width,background-color] duration-150 motion-reduce:transition-none',
              message.id === active ? 'w-5 bg-foreground' : 'w-3 bg-foreground/20 group-hover:bg-foreground/35',
            )} />
          </span>
        ))}
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner side="left" align="center" sideOffset={4} collisionPadding={12} className="z-50">
          <Popover.Popup
            ref={popup}
            initialFocus={() => popup.current?.querySelector<HTMLElement>('[aria-current]')}
            aria-label="Your messages"
            className="raised w-80 origin-(--transform-origin) overflow-hidden rounded-3xl border bg-popover text-popover-foreground outline-none transition-[scale,opacity] duration-150 data-ending-style:scale-95 data-ending-style:opacity-0 data-starting-style:scale-95 data-starting-style:opacity-0 motion-reduce:transition-none"
          >
            <MessageList messages={messages} active={active} online={online} onJump={id => {
              setOpen(false)
              onJump(id)
            }} />
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  )
}

function MessageList({ messages, active, online, onJump }: Props) {
  const list = useRef<HTMLDivElement>(null)

  useLayoutEffect(() => {
    const view = list.current!
    const row = view.querySelector<HTMLElement>('[aria-current]')
    if (row) view.scrollTop = row.offsetTop - view.clientHeight / 2 + row.offsetHeight / 2
  }, [])

  const move = (event: React.KeyboardEvent) => {
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key]
    if (!step) return
    event.preventDefault()
    const rows = [...list.current!.querySelectorAll<HTMLElement>('button:not(:disabled)')]
    const focused = rows.indexOf(document.activeElement as HTMLElement)
    const from = focused < 0 ? rows.findIndex(row => row.hasAttribute('aria-current')) : focused
    rows[Math.max(0, Math.min(from + step, rows.length - 1))]?.focus()
  }

  return (
    <div ref={list} onKeyDown={move} className="relative max-h-96 overflow-y-auto p-1.5">
      {messages.map(message => (
        <button
          key={message.id}
          disabled={!message.loaded && !online}
          aria-current={message.id === active || undefined}
          onClick={() => onJump(message.id)}
          className="block w-full truncate rounded-2xl px-3 py-2 text-left text-sm text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:bg-accent focus-visible:text-foreground disabled:pointer-events-none disabled:opacity-50 aria-[current]:font-medium aria-[current]:text-foreground"
        >
          {message.text}
        </button>
      ))}
    </div>
  )
}
