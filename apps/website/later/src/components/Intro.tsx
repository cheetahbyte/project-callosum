/** Every section opens the same way: one headline, one sentence. */
export function Intro({ title, children, className = 'text-soft' }: { title: string; children: string; className?: string }) {
  return (
    <div>
      <h2 className="display">{title}</h2>
      <p className={`mt-5 max-w-[30em] text-[clamp(1.06rem,1.4vw,1.25rem)] leading-normal ${className}`}>{children}</p>
    </div>
  )
}
