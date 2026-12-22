export function Mark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 8 48 32" fill="currentColor" className={className} aria-hidden>
      <path d="M21 9.85V13.8C18.52 16.48 17 20.06 17 24C17 27.94 18.52 31.52 21 34.2V38.15C19.44 38.7 17.75 39 16 39C7.72 39 1 32.28 1 24C1 15.72 7.72 9 16 9C17.75 9 19.44 9.3 21 9.85Z" />
      <path d="M31 24C31 20.06 29.48 16.48 27 13.8V9.85C28.56 9.3 30.25 9 32 9C40.28 9 47 15.72 47 24C47 32.28 40.28 39 32 39C30.25 39 28.56 38.7 27 38.15V34.2C29.48 31.52 31 27.94 31 24Z" />
    </svg>
  )
}
