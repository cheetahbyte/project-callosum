import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { SidebarTrigger } from '@/components/ui/sidebar'
import { setTheme, useTheme } from '@/lib/theme'
import { readSounds, saveSounds } from '@/lib/sounds'

export function Settings() {
  const theme = useTheme()
  const [sound, setSound] = useState(readSounds)
  return (
    <div className="flex-1 overflow-y-auto">
      <SidebarTrigger className="m-3 size-8 rounded-full text-muted-foreground" />
      <div className="mx-auto max-w-2xl px-6 py-8">
        <h1 className="text-3xl font-semibold tracking-tight">Settings</h1>
        <p className="mt-2 mb-8 text-sm text-muted-foreground">Preferences for this browser.</p>
        <section className="flex items-center justify-between border-y py-5">
          <h2 className="font-medium">Appearance</h2>
          <div className="flex gap-1 rounded-xl bg-muted p-1">
            {(['light', 'dark'] as const).map((mode) => (
              <Button
                key={mode}
                size="sm"
                variant={theme === mode ? 'outline' : 'ghost'}
                className="capitalize"
                aria-pressed={theme === mode}
                onClick={() => setTheme(mode)}
              >
                {mode}
              </Button>
            ))}
          </div>
        </section>
        <section className="flex items-center justify-between gap-4 py-5">
          <div><h2 className="font-medium">Notification sound</h2>
          <p className="mt-1 text-sm text-muted-foreground">Only when the current thread succeeds, fails, or needs your input. Subagents stay silent.</p></div>
          <div className="flex gap-1 rounded-xl bg-muted p-1" role="group" aria-label="Notification sound">
            {(['Off', 'Wood'] as const).map((mode) => (
              <Button
                key={mode}
                size="sm"
                variant={sound === mode ? 'outline' : 'ghost'}
                aria-pressed={sound === mode}
                onClick={() => {
                  saveSounds(mode)
                  setSound(mode)
                }}
              >
                {mode}
              </Button>
            ))}
          </div>
        </section>
      </div>
    </div>
  )
}
