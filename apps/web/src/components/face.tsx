import type { AvatarDefinition, AvatarState, MountedAvatar } from '@orbiq-one/bot-mascot/mount'
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { cn } from '@/lib/utils'
import bear from '@/mascots/bear.json'
import penguin from '@/mascots/penguin.json'

type Engine = typeof import('@/mascots/engine')

const definitions: Record<string, AvatarDefinition> = {
  crumble: bear as AvatarDefinition,
  johannes: penguin as AvatarDefinition,
}

let loaded: Engine | undefined
const loading = import('@/mascots/engine').then(engine => (loaded = engine))

type FaceProps = { assistant: import('@/mock/data').Assistant; state?: AvatarState; live?: boolean; className?: string }

export function Face({ assistant, state = 'idle', live = false, className }: FaceProps) {
  const { id, face, color } = assistant
  const definition = face?.definition ?? definitions[id]
  const fingerprint = JSON.stringify([definition, face?.material, color])
  const host = useRef<HTMLSpanElement>(null)
  const avatar = useRef<MountedAvatar>(undefined)
  const [engine, setEngine] = useState(loaded)
  const stillState = live ? undefined : state

  useEffect(() => {
    let current = true
    if (!engine) loading.then(ready => current && setEngine(ready), error => console.error('Avatars failed to load', error))
    return () => { current = false }
  }, [engine])

  useLayoutEffect(() => {
    if (!engine || !definition) return
    const mounted = engine.mount(host.current!, definition, {
      ...(face && { color, material: engine.material(face.material) }), state, still: !live, followPointer: live, interactive: live })
    avatar.current = mounted
    return () => mounted.destroy()
  }, [engine, fingerprint, live, stillState])

  useEffect(() => avatar.current?.update({ state }), [state])

  if (!definition) return <span aria-hidden className={cn('grid shrink-0 place-items-center rounded-full bg-accent text-muted-foreground', className)}><span className="size-1/3 rounded-full bg-current opacity-50" /></span>

  return <span ref={host} aria-hidden className={cn('relative block shrink-0', className)} />
}
