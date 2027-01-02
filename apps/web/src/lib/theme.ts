import { useSyncExternalStore } from 'react'

export type Theme = 'light' | 'dark'

const listeners = new Set<() => void>()
const read = (): Theme => (document.documentElement.classList.contains('dark') ? 'dark' : 'light')

function updateFavicon(theme: Theme) {
  const link = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (!link) return
  const source = link.dataset.source ??= link.href
  if (theme === 'light') {
    link.href = source
    return
  }

  const icon = new Image()
  icon.onload = () => {
    if (read() !== 'dark') return
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 48
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.drawImage(icon, 0, 0, 48, 48)
    ctx.globalCompositeOperation = 'source-atop'
    ctx.fillStyle = source.endsWith('.svg') ? '#fafafa' : 'rgba(255,255,255,0.35)'
    ctx.fillRect(0, 0, 48, 48)
    link.href = canvas.toDataURL()
  }
  icon.src = source
}

export function setTheme(theme: Theme) {
  document.documentElement.classList.toggle('dark', theme === 'dark')
  updateFavicon(theme)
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
