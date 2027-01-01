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

type FaceProps = { id: string; state?: AvatarState; live?: boolean; className?: string }

export function Face({ id, state = 'idle', live = false, className }: FaceProps) {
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
    if (!engine) return
    const mounted = engine.mount(host.current!, definitions[id]!, { state, still: !live, followPointer: live, interactive: live })
    avatar.current = mounted
    return () => mounted.destroy()
  }, [engine, id, live, stillState])

  useEffect(() => avatar.current?.update({ state }), [state])

  return <span ref={host} aria-hidden className={cn('relative block shrink-0', className)} />
}
