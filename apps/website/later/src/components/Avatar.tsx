import { useEffect, useRef } from 'react'
import type { AvatarDefinition, AvatarState, MountedAvatar } from '@orbiq-one/bot-mascot/mount'

export const shapes = ['chat', 'mug', 'lightbulb', 'sprout', 'controller', 'barbell', 'watering-can', 'nimbus'] as const
export const materials = ['fluffy', 'glass', 'soft', 'matte', 'metal', 'flat'] as const
export interface Look { shape: (typeof shapes)[number]; material: (typeof materials)[number]; color: string }

/** The custom silhouette from spec 0062. */
export const nimbus: AvatarDefinition = {
  version: 1, id: 'nimbus', name: 'Nimbus',
  body: { path: 'M20 60 Q5 30 35 25 Q50 8 70 25 Q94 25 90 60 Q85 90 50 85 Q15 90 20 60 Z' },
  eyes: { x: 50, y: 45, spacing: 18, scale: 1.1 },
}

let engine: Promise<{ wasm: any; mount: typeof import('@orbiq-one/bot-mascot/mount') }> | undefined
const load = () => (engine ??= (async () => {
  const [wasm, mount] = await Promise.all([import('@orbiq-one/bot-mascot'), import('@orbiq-one/bot-mascot/mount')])
  await wasm.default()
  return { wasm, mount }
})())

/** The same renderer the Mac app uses, compiled to WebAssembly. */
export function Avatar({ look, state = 'idle', mood = 'neutral', label, className }: { look: Look; state?: AvatarState; mood?: 'neutral' | 'happy'; label: string; className?: string }) {
  const host = useRef<HTMLDivElement>(null)
  const mounted = useRef<MountedAvatar | null>(null)
  const options = useRef<() => Promise<any>>(null)
  options.current = async () => {
    const { wasm, mount } = await load()
    return {
      definition: look.shape === 'nimbus' ? nimbus : JSON.parse(wasm.getExampleJson(look.shape)),
      material: look.material === 'flat' ? 'flat' : mount[look.material],
      color: look.color, state, mood, label, followPointer: true, reducedMotion: 'system',
    }
  }
  useEffect(() => {
    let gone = false
    const io = new IntersectionObserver(async ([e]) => {
      if (!e.isIntersecting) return
      io.disconnect()
      const { wasm, mount } = await load()
      const initial = await options.current!()
      if (!gone && host.current) mounted.current = mount.mountAvatar(wasm, host.current, initial)
    }, { rootMargin: '400px' })
    io.observe(host.current!)
    return () => { gone = true; io.disconnect(); mounted.current?.destroy(); mounted.current = null }
  }, [])
  useEffect(() => {
    let stale = false
    if (mounted.current) void options.current!().then((o) => { if (!stale) mounted.current?.update(o) })
    return () => { stale = true }
  }, [look, state, mood, label])
  return <div ref={host} className={`aspect-square ${className ?? ''}`} />
}
