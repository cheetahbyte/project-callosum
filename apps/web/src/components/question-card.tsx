import { useEffect, useState } from 'react'
import { Face } from '@/components/face'
import { ArrowUpIcon } from '@/components/icons'
import { Button } from '@/components/ui/button'
import { Kbd } from '@/components/ui/kbd'
import { cn } from '@/lib/utils'
import type { Assistant, Question } from '@/mock/data'

type Props = { question: Question; assistant?: Assistant; disabled: boolean; onAnswer: (text: string) => void }

export function QuestionCard({ question, assistant, disabled, onAnswer }: Props) {
  const [text, setText] = useState('')

  useEffect(() => {
    const choose = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement
      if (disabled || event.metaKey || event.ctrlKey || event.altKey || target.closest('input, textarea, [role=dialog], [role=menu]')) return
      const option = question.options[Number(event.key) - 1]
      if (option) onAnswer(option.label)
    }
    addEventListener('keydown', choose)
    return () => removeEventListener('keydown', choose)
  }, [disabled, onAnswer, question])

  return (
    <section aria-label="Question" className="raised relative rounded-[28px] border bg-card p-2">
      {assistant && <Face live assistant={assistant} state={disabled ? 'sleeping' : 'question'} className="absolute -top-11 left-5 size-13" />}
      <h2 className="px-3.5 pt-3.5 pb-2 text-base font-medium">{question.title}</h2>
      {question.options.map((option, index) => (
        <button
          key={option.label}
          disabled={disabled}
          onClick={() => onAnswer(option.label)}
          className="flex w-full items-start gap-3 rounded-[18px] px-3.5 py-2.5 text-left transition-colors outline-none hover:bg-accent focus-visible:ring-3 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-50"
        >
          <Kbd className="mt-0.5">{index + 1}</Kbd>
          <span className="min-w-0 text-base leading-6">
            {option.label}
            {option.recommended && <span className={cn('ml-2 text-[13px]', assistant ? 'assistant-ink' : 'text-muted-foreground')}>Recommended</span>}
            {option.reason && <span className="block text-sm leading-5 text-muted-foreground">{option.reason}</span>}
          </span>
        </button>
      ))}
      <form
        className="mt-1.5 flex items-center gap-2 rounded-full bg-secondary py-1 pr-1 pl-4"
        onSubmit={event => {
          event.preventDefault()
          if (text.trim() && !disabled) onAnswer(text.trim())
        }}
      >
        <input
          value={text}
          onChange={event => setText(event.currentTarget.value)}
          aria-label="Your own answer"
          placeholder="Or write your own answer"
          className="min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-muted-foreground"
        />
        <Button type="submit" size="icon" aria-label="Send answer" disabled={!text.trim() || disabled} className={cn('size-9 rounded-full disabled:bg-accent disabled:text-muted-foreground disabled:opacity-100', assistant && 'bg-(--assistant) text-black hover:bg-(--assistant)/85')}>
          <ArrowUpIcon />
        </Button>
      </form>
    </section>
  )
}
