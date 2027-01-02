import { play, unlock } from '@anaarsonist/ruido'
import { wood } from '@anaarsonist/ruido/themes'
import { useEffect, useRef, useState } from 'react'
import type { Chat } from '@/mock/data'

const key = 'callosum.sounds'
type Mode = 'Off' | 'Wood'

export function readSounds(): Mode {
  try {
    const value = JSON.parse(localStorage.getItem(key) ?? 'null')
    if (value === 'Wood' || value === 'Acrylic' || (value?.enabled === true && value.volume > 0)) return 'Wood'
  } catch {
    return 'Off'
  }
  return 'Off'
}

let current = readSounds()
export function saveSounds(mode: Mode) {
  current = mode
  try {
    localStorage.setItem(key, JSON.stringify(mode))
  } catch {
    return
  }
}

type NotificationSound = 'success' | 'error' | 'notify'

function notify(sound: NotificationSound) {
  if (current === 'Wood') play(sound, { theme: wood, volume: 0.35 })
}

export function useThreadNotifications(chat: Chat | undefined, sample: boolean, title: string, page: string) {
  const [unread, setUnread] = useState(0)

  useEffect(() => {
    document.title = `${unread ? `(${unread}) ` : ''}${title} | Callosum`
  }, [title, unread])

  useEffect(() => {
    setUnread(0)
    const clear = () => {
      if (!document.hidden && document.hasFocus()) setUnread(0)
    }
    window.addEventListener('focus', clear)
    document.addEventListener('visibilitychange', clear)
    return () => {
      window.removeEventListener('focus', clear)
      document.removeEventListener('visibilitychange', clear)
    }
  }, [page])

  const previous = useRef<Chat | undefined>(undefined)
  useEffect(() => {
    const enable = () => {
      if (current === 'Wood') void unlock()
    }
    window.addEventListener('click', enable)
    window.addEventListener('keydown', enable)
    return () => {
      window.removeEventListener('click', enable)
      window.removeEventListener('keydown', enable)
    }
  }, [])

  useEffect(() => {
    const before = previous.current
    previous.current = chat
    if (!chat || before?.id !== chat.id) return
    const question = sample ? chat.question?.title : chat.directQuestion
    const prior = sample ? before.question?.title : before.directQuestion
    const finished = before.status === 'running' && chat.status !== 'running' && chat.blocks.at(-1)?.type !== 'stopped'
    if (finished || (question && question !== prior)) {
      if (document.hidden || !document.hasFocus()) setUnread(n => n + 1)
      const failed = chat.status === 'failed' || chat.blocks.at(-1)?.type === 'failure'
      notify(question && question !== prior ? 'notify' : failed ? 'error' : 'success')
    }
  }, [chat, sample])
}
