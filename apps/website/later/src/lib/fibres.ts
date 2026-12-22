/** Fibres of a corpus callosum: each leaves one hemisphere, crosses the bridge and fans out in the other. */
export interface Fibre {
  /** x, y pairs from the left end to the right end, in -1..1. */
  pts: Float32Array
  /** Hidden depth direction, 0..1. Coloured green. */
  depth: number
}

export const STEPS = 56

function random(seed: number) {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/** `open` is the angle in degrees left clear beside the headline. */
export function buildFibres(count: number, open = 22, seed = 7): Fibre[] {
  const rnd = random(seed)
  const noise = (a: number) => (rnd() + rnd() + rnd() - 1.5) * a
  return Array.from({ length: count }, () => {
    const side = rnd() < 0.5 ? -1 : 1
    const rank = rnd() ** 0.85
    const crossing = side * (0.012 + 0.15 * rank) + noise(0.012)
    // Innermost fibres reach the far edges, outermost ones turn up beside the midline.
    const end = (dir: number) => {
      const a = ((open + (62 - open) * rank + noise(7)) * Math.PI) / 180
      const r = 1.04 + noise(0.2)
      return [dir * Math.cos(a) * r, side * Math.sin(a) * r]
    }
    const halves = [end(-1), end(1)].map(([ex, ey]) => {
      const c1 = [ex * (0.66 + noise(0.06)), ey * (0.5 + noise(0.1))]
      const c2 = [Math.sign(ex) * (0.3 + 0.06 * (1 - rank)), crossing]
      return (t: number) => {
        const u = 1 - t
        const b = [u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t]
        return [b[1] * c2[0] + b[2] * c1[0] + b[3] * ex, b[0] * crossing + b[1] * c2[1] + b[2] * c1[1] + b[3] * ey]
      }
    })
    const phase = rnd() * 6.28
    const amp = 0.004 + rnd() * 0.007
    // Shift the joints of each fibre so they don't line up as seams across the bridge.
    const jitter = rnd() - 0.5
    const pts = new Float32Array((STEPS + 1) * 2)
    for (let i = 0; i <= STEPS; i++) {
      const even = (i / STEPS) * 2 - 1
      const s = even + ((jitter * 2) / STEPS) * (1 - Math.abs(even))
      const [x, y] = halves[s < 0 ? 0 : 1](Math.abs(s))
      pts[i * 2] = x
      pts[i * 2 + 1] = y + Math.sin(s * 7 + phase) * amp
    }
    return { pts, depth: rnd() < 0.34 ? 0.7 + rnd() * 0.5 : 0 }
  })
}

export type Palette = Record<'across' | 'along' | 'back', readonly [number, number, number]>
export const onLight: Palette = { across: [222, 38, 38], along: [30, 74, 222], back: [6, 146, 88] }
export const onDark: Palette = { across: [255, 84, 72], along: [92, 132, 255], back: [40, 206, 134] }

export function colour(p: Palette, dx: number, dy: number, dz: number) {
  // Cubed rather than squared: mixed directions stay a colour instead of turning grey.
  const [x, y, z] = [dx, dy, dz].map((d) => Math.abs(d) ** 3)
  const n = x + y + z || 1
  const [a, b, c] = [x / n, y / n, z / n]
  const mix = (i: 0 | 1 | 2) => Math.round(p.across[i] * a + p.along[i] * b + p.back[i] * c)
  return `rgb(${mix(0)} ${mix(1)} ${mix(2)})`
}
