import { useSyncExternalStore } from 'react'

export type Theme = 'light' | 'dark'

const listeners = new Set<() => void>()
const read = (): Theme => (document.documentElement.classList.contains('dark') ? 'dark' : 'light')

export function setTheme(theme: Theme) {
  document.documentElement.classList.toggle('dark', theme === 'dark')
  localStorage.setItem('theme', theme)
  listeners.forEach(notify => notify())
}

export function restoreTheme() {
  if (localStorage.getItem('theme') === 'dark') setTheme('dark')
}

export function useTheme() {
  return useSyncExternalStore(notify => {
    listeners.add(notify)
    return () => listeners.delete(notify)
  }, read)
}
