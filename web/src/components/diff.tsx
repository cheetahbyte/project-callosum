import { PatchDiff } from '@pierre/diffs/react'
import { useTheme } from '@/lib/theme'

const options = {
  theme: { dark: 'pierre-dark', light: 'pierre-light' },
  diffStyle: 'unified',
  diffIndicators: 'bars',
  hunkSeparators: 'simple',
  overflow: 'scroll',
} as const

const style = {
  '--diffs-dark-bg': 'var(--card)',
  '--diffs-light-bg': 'var(--card)',
  '--diffs-bg-addition-override': 'color-mix(in oklab, var(--card) var(--diff-base), #5ecc71)',
  '--diffs-bg-deletion-override': 'color-mix(in oklab, var(--card) var(--diff-base), #ff6762)',
  '--diffs-bg-addition-number-override': 'color-mix(in oklab, var(--card) var(--diff-base), #5ecc71)',
  '--diffs-bg-deletion-number-override': 'color-mix(in oklab, var(--card) var(--diff-base), #ff6762)',
  '--diffs-bg-addition-emphasis-override': 'rgb(94 204 113 / 0.2)',
  '--diffs-bg-deletion-emphasis-override': 'rgb(255 103 98 / 0.2)',
  '--diffs-font-size': '13px',
  '--diffs-line-height': '22px',
} as React.CSSProperties

export default function Diff({ patch }: { patch: string }) {
  const themeType = useTheme()
  return <PatchDiff patch={patch} options={{ ...options, themeType }} style={style} className="overflow-hidden rounded-[20px] border" />
}
