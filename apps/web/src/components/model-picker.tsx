import { Popover } from '@base-ui/react/popover'
import { Slider } from '@base-ui/react/slider'
import { useEffect, useRef, useState } from 'react'
import { CheckIcon, ChevronRightIcon, RefreshIcon } from '@/components/icons'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { effortNames, type Effort, type ModelCatalog, type ModelChoice, type ModelOption } from '@/mock/data'

type Props = { catalog: ModelCatalog; choice: ModelChoice; onChange: (choice: ModelChoice) => void; color?: string; className?: string }

function findModel(models: ModelOption[], target?: { upstream?: string; model?: string }) {
  if (!target?.model) return undefined
  return models.find(item => item.name === target.model && (!target.upstream || item.upstream === target.upstream))
}

function defaultEffort(model: ModelOption, fallback?: Effort): Effort | undefined {
  if (model.efforts.length === 0) return undefined
  if (model.standard && model.efforts.includes(model.standard)) return model.standard
  if (fallback && model.efforts.includes(fallback)) return fallback
  return model.efforts.includes('medium') ? 'medium' : model.efforts[0]
}

export function ModelPicker({ catalog, choice, onChange, color, className }: Props) {
  const [open, setOpen] = useState(false)
  const [listing, setListing] = useState(false)
  const [note, setNote] = useState('')
  const { models, defaultModel } = catalog
  if (models.length === 0) return null
  const fallback = findModel(models, defaultModel) ?? models[0]!
  const model = findModel(models, choice) ?? fallback
  const effort = choice.effort ?? defaultEffort(model, !choice.model ? defaultModel?.effort : undefined)

  const pick = (option?: ModelOption) => {
    const next = option ?? fallback
    const keeps = !choice.effort || next.efforts.includes(choice.effort)
    setNote(keeps ? '' : `${effortNames[choice.effort!]} isn't available for ${next.name}`)
    onChange({ upstream: option?.upstream, model: option?.name, effort: keeps ? choice.effort : undefined })
    setListing(false)
  }

  return (
    <Popover.Root
      open={open}
      onOpenChange={next => {
        setOpen(next)
        if (!next) return
        setListing(false)
        setNote('')
      }}
    >
      <Popover.Trigger render={<Button variant="ghost" className={cn('h-10 gap-1 rounded-full px-3.5 font-normal', className)} />}>
        {model.name}
        {effort && <span className="text-muted-foreground max-sm:sr-only">{effortNames[effort]}</span>}
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner side="top" align="end" sideOffset={16} collisionPadding={12} className="z-50">
          <Popover.Popup
            aria-label="Model and effort"
            style={{ '--assistant': color ?? 'var(--primary)' } as React.CSSProperties}
            className="raised w-64 origin-(--transform-origin) rounded-3xl border bg-popover text-popover-foreground outline-none transition-[scale,opacity] duration-150 data-ending-style:scale-95 data-ending-style:opacity-0 data-starting-style:scale-95 data-starting-style:opacity-0 motion-reduce:transition-none"
          >
            {listing ? <ModelList models={models} defaultName={defaultModel?.model ?? fallback.name} selected={choice} onPick={pick} /> : (
              <div className="relative p-3 text-center">
                {(choice.model || choice.effort) && (
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label="Reset to default"
                    className="absolute top-2.5 right-2.5 rounded-full text-muted-foreground"
                    onClick={() => {
                      setNote('')
                      onChange({})
                    }}
                  >
                    <RefreshIcon className="-scale-x-100" />
                  </Button>
                )}
                {effort && <p className={cn('text-[15px] leading-5 font-medium', color && 'assistant-ink')}>{effortNames[effort]}</p>}
                <button
                  onClick={() => setListing(true)}
                  className={cn('inline-flex items-center gap-0.5 rounded-md px-1.5 leading-5 outline-none focus-visible:ring-3 focus-visible:ring-ring/50', effort ? 'text-[13px] text-muted-foreground hover:text-foreground' : 'text-[15px] font-medium')}
                >
                  {model.name}
                  <ChevronRightIcon className="size-3" />
                </button>
                {effort && model.efforts.length > 1
                  ? <EffortSlider efforts={model.efforts} value={effort} onChange={value => {
                      setNote('')
                      onChange({ ...choice, effort: value })
                    }} />
                  : <p className="pb-1 text-[13px] text-muted-foreground">This model has no effort setting</p>}
                <p role="status" className={cn('text-xs text-muted-foreground', note && 'pt-2.5')}>{note}</p>
              </div>
            )}
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  )
}

function EffortSlider({ efforts, value, onChange }: { efforts: Effort[]; value: Effort; onChange: (value: Effort) => void }) {
  const index = Math.max(0, efforts.indexOf(value))
  const last = efforts.length - 1
  return (
    <Slider.Root value={index} min={0} max={last} step={1} thumbAlignment="edge" onValueChange={next => onChange(efforts[next]!)} className="mt-3">
      <Slider.Control className="flex h-7 cursor-pointer touch-none items-center">
        <Slider.Track className="h-6 w-full rounded-full bg-foreground/10">
          <Slider.Indicator className="rounded-full bg-(--assistant) transition-[width] duration-150" />
          {efforts.map((effort, position) => (
            <span
              key={effort}
              className={cn('absolute top-1/2 size-1 -translate-1/2 rounded-full', position < index ? 'bg-background/50' : 'bg-foreground/25')}
              style={{ left: `calc(14px + (100% - 28px) * ${position / last})` }}
            />
          ))}
          <Slider.Thumb
            aria-label="Effort"
            getAriaValueText={(_, next) => effortNames[efforts[next]!]}
            className="size-7 rounded-full border border-black/8 bg-white shadow-sm outline-none transition-[left,inset-inline-start] duration-150 has-focus-visible:ring-3 has-focus-visible:ring-ring/50"
          />
        </Slider.Track>
      </Slider.Control>
    </Slider.Root>
  )
}

function ModelList({ models, defaultName, selected, onPick }: { models: ModelOption[]; defaultName: string; selected: ModelChoice; onPick: (option?: ModelOption) => void }) {
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => list.current?.querySelector<HTMLElement>('[aria-checked=true]')?.focus(), [])

  const duplicates = new Set(models.filter((item, i) => models.findIndex(other => other.name === item.name) !== i).map(item => item.name))

  const move = (event: React.KeyboardEvent) => {
    const step = { ArrowDown: 1, ArrowUp: -1 }[event.key]
    if (!step) return
    event.preventDefault()
    const rows = [...list.current!.querySelectorAll<HTMLElement>('[role=radio]')]
    rows[(rows.indexOf(document.activeElement as HTMLElement) + step + rows.length) % rows.length]?.focus()
  }

  return (
    <div ref={list} role="radiogroup" aria-label="Select model" onKeyDown={move} className="max-h-80 overflow-y-auto p-1.5">
      <p aria-hidden className="px-3 pt-2 pb-1.5 text-[13px] text-muted-foreground">Select model</p>
      <ModelRow name="Default" detail={`${defaultName}, set in Soma`} checked={!selected.model} onPick={() => onPick()} />
      {models.map(model => (
        <ModelRow
          key={`${model.upstream ?? ''}/${model.name}`}
          name={model.name}
          detail={duplicates.has(model.name) ? model.upstream : undefined}
          checked={selected.model === model.name && (!selected.upstream || selected.upstream === model.upstream)}
          onPick={() => onPick(model)}
        />
      ))}
    </div>
  )
}

function ModelRow({ name, detail, checked, onPick }: { name: string; detail?: string; checked: boolean; onPick: () => void }) {
  return (
    <button
      role="radio"
      aria-checked={checked}
      tabIndex={checked ? 0 : -1}
      onClick={onPick}
      onPointerMove={event => event.currentTarget.focus({ preventScroll: true })}
      className="flex w-full items-center gap-2 rounded-2xl px-3 py-1.5 text-left text-[15px] leading-5 outline-none focus:bg-accent"
    >
      <span className="min-w-0 flex-1">{name}{detail && <span className="block text-[13px] text-muted-foreground">{detail}</span>}</span>
      {checked && <CheckIcon className="size-4 text-muted-foreground" />}
    </button>
  )
}
