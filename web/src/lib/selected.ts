import { useCallback, useEffect, useState } from 'react'

const fromHash = () => decodeURIComponent(location.hash.slice(1))

export function useSelected(fallback: string) {
  const [selected, setSelected] = useState(() => fromHash() || fallback)

  const open = useCallback((id: string) => {
    setSelected(id)
    history.pushState(null, '', `#${id}`)
  }, [])

  useEffect(() => {
    const sync = () => setSelected(fromHash() || fallback)
    addEventListener('popstate', sync)
    return () => removeEventListener('popstate', sync)
  }, [fallback])

  return [selected, open] as const
}
