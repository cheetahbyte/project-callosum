import { useEffect, useRef, useState } from 'react'

/** True once the element has been at least `amount` visible. */
export function useSeen<T extends Element>(amount = 0.35) {
  const ref = useRef<T>(null)
  const [seen, setSeen] = useState(false)
  useEffect(() => {
    if (!ref.current || seen) return
    const io = new IntersectionObserver(([e]) => e.isIntersecting && setSeen(true), { threshold: amount })
    io.observe(ref.current)
    return () => io.disconnect()
  }, [seen, amount])
  return [ref, seen] as const
}

export const sleep = (ms: number) => new Promise<void>((r) => setTimeout(r, ms))
