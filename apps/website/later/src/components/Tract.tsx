import { useEffect, useRef } from 'react'
import { STEPS, buildFibres, colour, onDark, onLight } from '../lib/fibres'

interface Pulse { fibre: number; t: number; speed: number }

/** The drawn bundle, with messages crossing it. In portrait the hemispheres stack. */
export function Tract({ dark = false, count = 1500, className = '' }: { dark?: boolean; count?: number; className?: string }) {
  const host = useRef<HTMLDivElement>(null)
  const still = useRef<HTMLCanvasElement>(null)
  const live = useRef<HTMLCanvasElement>(null)

  useEffect(() => {
    const el = host.current!
    const base = still.current!.getContext('2d')!
    const top = live.current!.getContext('2d')!
    const calm = matchMedia('(prefers-reduced-motion: reduce)').matches
    const palette = dark ? onDark : onLight
    const fibres = buildFibres(innerWidth < 700 ? Math.round(count * 0.6) : count, el.clientHeight > el.clientWidth ? 46 : 22)
    let w = 0, h = 0, grown = 0, raf = 0, visible = true, last = 0
    let pointer: [number, number] | null = null
    const pulses: Pulse[] = []

    const at = (f: number, i: number): [number, number] => {
      const x = fibres[f].pts[i * 2], y = fibres[f].pts[i * 2 + 1]
      return h > w ? [w / 2 + (y * w) / 2, h / 2 + (x * h) / 2] : [w / 2 + (x * w) / 2, h / 2 + (y * h) / 2]
    }

    // Segments grow outward from the midline and accumulate, so nothing is ever redrawn.
    const grow = (from: number, to: number) => {
      base.globalCompositeOperation = dark ? 'lighter' : 'multiply'
      base.globalAlpha = dark ? 0.2 : 0.3
      base.lineWidth = 0.9
      const mid = STEPS / 2
      for (let k = from; k < to; k++) {
        for (let f = 0; f < fibres.length; f++) {
          for (const [a, b] of [[mid + k, mid + k + 1], [mid - k, mid - k - 1]]) {
            const p = at(f, a), q = at(f, b)
            const dx = q[0] - p[0], dy = q[1] - p[1]
            const [over, down] = h > w ? [dy, dx] : [dx, dy]
            base.strokeStyle = colour(palette, over, down, Math.hypot(dx, dy) * fibres[f].depth * (0.3 + (k / mid) * 1.6))
            base.beginPath()
            base.moveTo(p[0], p[1])
            base.lineTo(q[0], q[1])
            base.stroke()
          }
        }
      }
    }

    const size = () => {
      const dpr = Math.min(devicePixelRatio, 2)
      if (el.clientWidth === w && el.clientHeight === h) return
      w = el.clientWidth
      h = el.clientHeight
      for (const c of [still.current!, live.current!]) {
        c.width = w * dpr
        c.height = h * dpr
        c.getContext('2d')!.setTransform(dpr, 0, 0, dpr, 0, 0)
      }
      if (calm || grown > 0) { grow(0, STEPS / 2); grown = STEPS / 2 }
    }

    const spawn = (burst = false) => {
      let fibre = Math.floor(Math.random() * fibres.length)
      if (pointer) {
        let best = Infinity
        for (let n = 0; n < 60; n++) {
          const f = Math.floor(Math.random() * fibres.length)
          for (let i = 4; i < STEPS; i += 8) {
            const [x, y] = at(f, i)
            const d = (x - pointer[0]) ** 2 + (y - pointer[1]) ** 2
            if (d < best) { best = d; fibre = f }
          }
        }
      }
      const speed = (0.28 + Math.random() * 0.3) * (Math.random() < 0.5 ? -1 : 1)
      pulses.push({ fibre, t: speed > 0 ? 0 : 1, speed: burst ? speed * 1.9 : speed })
    }

    const frame = (now: number) => {
      raf = requestAnimationFrame(frame)
      if (!visible) { last = now; return }
      const dt = Math.min((now - last) / 1000, 0.05)
      last = now
      if (grown < STEPS / 2) { grow(grown, grown + 1); grown++; return }
      if (pulses.length < (pointer ? 44 : 22) && Math.random() < 0.4) spawn()
      top.clearRect(0, 0, w, h)
      top.lineCap = 'round'
      top.lineWidth = 2.6
      top.strokeStyle = dark ? '#fff' : `rgb(${palette.across.join(' ')})`
      for (let n = pulses.length - 1; n >= 0; n--) {
        const p = pulses[n]
        p.t += p.speed * dt
        if (p.t < 0 || p.t > 1) { pulses.splice(n, 1); continue }
        const head = p.t * STEPS, i = Math.min(Math.floor(head), STEPS - 1)
        const a = at(p.fibre, i), b = at(p.fibre, i + 1), m = head - i
        const x = a[0] + (b[0] - a[0]) * m, y = a[1] + (b[1] - a[1]) * m
        const l = Math.hypot(b[0] - a[0], b[1] - a[1]) || 1, dir = Math.sign(p.speed) * 20
        top.globalAlpha = Math.min(1, p.t * 8, (1 - p.t) * 8)
        top.beginPath()
        top.moveTo(x - ((b[0] - a[0]) / l) * dir, y - ((b[1] - a[1]) / l) * dir)
        top.lineTo(x, y)
        top.stroke()
      }
    }

    const move = (e: PointerEvent) => {
      const r = el.getBoundingClientRect()
      const inside = e.clientY > r.top && e.clientY < r.bottom
      pointer = inside && e.pointerType === 'mouse' ? [e.clientX - r.left, e.clientY - r.top] : null
    }
    // A click sends a volley across, through the fibres nearest to it.
    const press = (e: PointerEvent) => {
      const r = el.getBoundingClientRect()
      if (e.clientY < r.top || e.clientY > r.bottom || grown < STEPS / 2) return
      const before = pointer
      pointer = [e.clientX - r.left, e.clientY - r.top]
      for (let i = 0; i < 70 && pulses.length < 260; i++) spawn(true)
      pointer = before
    }
    const ro = new ResizeObserver(size)
    const io = new IntersectionObserver(([e]) => { visible = e.isIntersecting })
    size()
    ro.observe(el)
    io.observe(el)
    if (!calm) {
      addEventListener('pointermove', move, { passive: true })
      addEventListener('pointerdown', press, { passive: true })
      raf = requestAnimationFrame(frame)
    }
    return () => { cancelAnimationFrame(raf); ro.disconnect(); io.disconnect(); removeEventListener('pointermove', move); removeEventListener('pointerdown', press) }
  }, [dark, count])

  return (
    <div ref={host} aria-hidden className={`pointer-events-none absolute inset-0 ${className}`}>
      <canvas ref={still} className="absolute inset-0 size-full" />
      <canvas ref={live} className="absolute inset-0 size-full" />
    </div>
  )
}
