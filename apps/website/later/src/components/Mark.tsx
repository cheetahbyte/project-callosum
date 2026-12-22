export function Mark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 8 48 32" fill="currentColor" className={className} aria-hidden>
      <path d="M21 9.85V13.8C18.52 16.48 17 20.06 17 24C17 27.94 18.52 31.52 21 34.2V38.15C19.44 38.7 17.75 39 16 39C7.72 39 1 32.28 1 24C1 15.72 7.72 9 16 9C17.75 9 19.44 9.3 21 9.85Z" />
      <path d="M31 24C31 20.06 29.48 16.48 27 13.8V9.85C28.56 9.3 30.25 9 32 9C40.28 9 47 15.72 47 24C47 32.28 40.28 39 32 39C30.25 39 28.56 38.7 27 38.15V34.2C29.48 31.52 31 27.94 31 24Z" />
    </svg>
  )
}

export type CallState = 'running' | 'confirmed' | 'unknown' | 'not started'

/** State is carried by shape first, so it survives without colour. */
export function Glyph({ state, className = '' }: { state: CallState; className?: string }) {
  return (
    <svg viewBox="0 0 16 16" className={`size-4 shrink-0 ${className}`} aria-hidden fill="none" stroke="currentColor" strokeWidth="2">
      {state === 'confirmed' && <circle cx="8" cy="8" r="6" fill="currentColor" />}
      {state === 'not started' && <circle cx="8" cy="8" r="6" strokeDasharray="2.2 2.5" />}
      {state === 'unknown' && <><circle cx="8" cy="8" r="6" /><path d="M8 2a6 6 0 0 1 0 12z" fill="currentColor" stroke="none" /></>}
      {state === 'running' && <><circle cx="8" cy="8" r="6" opacity=".25" /><path d="M8 2a6 6 0 0 1 6 6" className="spin" /></>}
    </svg>
  )
}
