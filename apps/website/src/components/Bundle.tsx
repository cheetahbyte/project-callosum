import { useEffect, useRef, type RefObject } from 'react'
import { STEPS, buildFibres } from '../lib/fibres'

const HOLD_SECONDS = 1.5
const FLOATS = 8

/* One instance per fibre segment. `s` runs from -1 at the left end through 0 at the midline to 1. */
const vertex = `#version 300 es
layout(location=0) in vec4 seg;    // both ends, -1..1
layout(location=1) in vec4 info;   // s at each end, random per fibre, hidden depth
uniform vec2 size; uniform vec2 pointer; uniform float time, join;
out float s, seed, edge;

vec2 place(vec2 p, float s, float rnd) {
  vec2 q = p * size * vec2(.445, .45);
  // Loose ends drift, and reach for the pointer.
  float stop = .08 + .2 * rnd;
  float loose = (1. - join) * smoothstep(stop + .3, stop, abs(s));
  float a = time * (.5 + rnd * .7) + rnd * 40.;
  q += vec2(cos(a), sin(a * 1.3)) * loose * min(size.x, size.y) * .012;
  vec2 to = pointer - q;
  float near = exp(-dot(to, to) / pow(min(size.x, size.y) * .26, 2.));
  return q + to * near * (loose * .4 + .06);
}

void main() {
  int v = gl_VertexID;
  float end = float(v & 1), side = float(v >> 1) * 2. - 1.;
  vec2 a = place(seg.xy, info.x, info.z), b = place(seg.zw, info.y, info.z);
  vec2 d = b - a; vec2 dir = d / max(length(d), .0001);
  float width = 2.2;
  vec2 q = mix(a, b, end) + vec2(-dir.y, dir.x) * side * width;
  gl_Position = vec4(q / (size * .5) * vec2(1, -1), 0, 1);
  s = mix(info.x, info.y, end); seed = info.z; edge = side * width;
}`

const fragment = `#version 300 es
precision highp float;
in float s, seed, edge;
uniform float time, join, grow, wave, way;
out vec4 color;
void main() {
  float at = abs(s), stop = .08 + .2 * seed;
  // Grow in from the outer ends, then across the gap as the halves join.
  float front = mix(1.02, stop, grow) * (1. - join) - .001;
  if (at < front) discard;

  // Red where the halves meet, cooling to blue, then dissolving before the tips.
  float vary = fract(seed * 43.7) - .5;
  vec3 tint = mix(vec3(.86,.12,.15), vec3(.74,.20,.52), smoothstep(.16, .48, at + vary * .16));
  tint = mix(tint, vec3(.25,.33,.93), smoothstep(.36, .74, at + vary * .2));
  float fade = smoothstep(1., .5, at + vary * .16);
  float tip = join > .999 ? 1. : smoothstep(front, front + .05, at);
  float alpha = .42 * fade * mix(.35, 1., tip), radius = .5;

  // One fibre in ten carries a message.
  if (fract(seed * 97.13) < .1) {
    float speed = .07 + .1 * fract(seed * 31.7);
    float head = fract(time * speed + seed * 13.) * 2.4 - 1.2;
    float behind = head - s * (fract(seed * 57.3) < .5 ? 1. : -1.);
    float lit = step(0., behind) * smoothstep(.11, 0., behind) * fade;
    alpha = max(alpha, lit); radius += lit * .7;
    tint = mix(tint, vec3(.80,.04,.10), lit);
  }
  // Each new pair sends a soft swell from your half to the other.
  float swell = exp(-pow((s * way - wave) / .15, 2.)) * fade * (.35 + .65 * fract(seed * 11.7));
  alpha = mix(alpha, 1., swell * .75); radius += swell * .8;
  tint = mix(tint, vec3(.95,.14,.16), swell);

  color = vec4(tint, alpha * clamp(radius + .5 - abs(edge), 0., 1.));
}`

export function Bundle({ holding, joined, wave, back = false, onJoin, onProgress }: { holding: RefObject<boolean>; joined: boolean; wave: number; /** The wave starts from the assistant's half. */ back?: boolean; onJoin: () => void; onProgress: (join: number) => void }) {
  const canvas = useRef<HTMLCanvasElement>(null)
  const done = useRef(joined)
  done.current = joined
  const way = useRef(1)
  way.current = back ? -1 : 1
  const waveStart = useRef(-Infinity)
  useEffect(() => { if (wave > 0) waveStart.current = performance.now() }, [wave])

  useEffect(() => {
    const el = canvas.current!
    const calm = matchMedia('(prefers-reduced-motion: reduce)').matches
    const gl = el.getContext('webgl2', { alpha: false, antialias: true })
    let raf = 0, join = 0, grow = calm ? 1 : 0, last = performance.now(), told = false, count = 0
    // Slow devices get fewer fibres and pixels, in steps, until they keep up.
    let share = 1, slow = 0
    const aim = { x: 1e5, y: 1e5 }, seen = { x: 1e5, y: 1e5 }

    let draw = (_time: number) => {}
    if (gl) {
      const program = gl.createProgram()!
      for (const [type, source] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]] as const) {
        const shader = gl.createShader(type)!
        gl.shaderSource(shader, source)
        gl.compileShader(shader)
        gl.attachShader(program, shader)
      }
      gl.linkProgram(program)
      if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(program) ?? 'The fibre shader failed to link')
      gl.useProgram(program)
      const at = (name: string) => gl.getUniformLocation(program, name)
      const u = { size: at('size'), pointer: at('pointer'), time: at('time'), join: at('join'), grow: at('grow'), wave: at('wave'), way: at('way') }
      gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer())
      for (const i of [0, 1]) {
        gl.enableVertexAttribArray(i)
        gl.vertexAttribPointer(i, 4, gl.FLOAT, false, FLOATS * 4, i * 16)
        gl.vertexAttribDivisor(i, 1)
      }
      gl.enable(gl.BLEND)
      gl.blendFunc(gl.SRC_ALPHA, gl.ONE_MINUS_SRC_ALPHA)
      gl.clearColor(251 / 255, 252 / 255, 253 / 255, 1) // --color-panel

      {
        const fibres = buildFibres(innerWidth < 700 ? 800 : 1300, 20)
        const data = new Float32Array(fibres.length * STEPS * FLOATS)
        let o = 0
        fibres.forEach(({ pts, depth }, f) => {
          const rnd = (f * 0.618034) % 1
          for (let i = 0; i < STEPS; i++, o += FLOATS) {
            data.set(pts.subarray(i * 2, i * 2 + 4), o)
            data.set([(i / STEPS) * 2 - 1, ((i + 1) / STEPS) * 2 - 1, rnd, depth], o + 4)
          }
        })
        gl.bufferData(gl.ARRAY_BUFFER, data, gl.STATIC_DRAW)
        count = fibres.length * STEPS
      }

      draw = (time) => {
        const w = el.clientWidth, h = el.clientHeight, dpr = share < 1 ? 1 : Math.min(devicePixelRatio, 2)
        if (el.width !== Math.round(w * dpr) || el.height !== Math.round(h * dpr)) {
          el.width = Math.round(w * dpr)
          el.height = Math.round(h * dpr)
          gl.viewport(0, 0, el.width, el.height)
        }
        gl.uniform2f(u.size, w, h)
        gl.uniform2f(u.pointer, seen.x - w / 2, seen.y - h / 2)
        gl.uniform1f(u.time, time)
        gl.uniform1f(u.join, join * join * (3 - 2 * join))
        gl.uniform1f(u.grow, 1 - (1 - grow) ** 3)
        gl.uniform1f(u.way, way.current)
        gl.uniform1f(u.wave, calm ? 9 : Math.min(9, -1.3 + (performance.now() - waveStart.current) / 620))
        gl.clear(gl.COLOR_BUFFER_BIT)
        gl.drawArraysInstanced(gl.TRIANGLE_STRIP, 0, 4, Math.floor(count * share))
      }
    }

    const frame = (now: number) => {
      raf = requestAnimationFrame(frame)
      const dt = Math.min((now - last) / 1000, 0.5)
      last = now
      slow = dt > 0.045 ? slow + 1 : Math.max(0, slow - 1)
      if (slow > 6 && share > 0.2) { share /= 2; slow = 0 }
      grow = Math.min(1, grow + dt / 1.8)
      const on = done.current || holding.current
      join = Math.max(0, Math.min(1, join + (on ? dt / HOLD_SECONDS : -dt / 0.7)))
      if (!told) onProgress(join)
      if (join === 1 && !told) { told = true; onJoin() }
      if (seen.x > 9e4) Object.assign(seen, aim)
      seen.x += (aim.x - seen.x) * Math.min(1, dt * 7)
      seen.y += (aim.y - seen.y) * Math.min(1, dt * 7)
      draw(calm ? 3 : now / 1000)
    }
    const move = (e: PointerEvent) => { if (!calm) { const r = el.getBoundingClientRect(); aim.x = e.clientX - r.left; aim.y = e.clientY - r.top } }
    addEventListener('pointermove', move, { passive: true })
    raf = requestAnimationFrame(frame)
    return () => { cancelAnimationFrame(raf); removeEventListener('pointermove', move) }
  }, [holding, onJoin, onProgress])

  return <canvas ref={canvas} aria-hidden className="absolute inset-0 size-full" />
}
