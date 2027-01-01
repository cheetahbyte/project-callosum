import { cn } from "@/lib/utils"

export function Spinner({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      role="status"
      aria-label="Working"
      className={cn("size-3.5 shrink-0 animate-spin rounded-full border-2 border-foreground/15 border-t-foreground/70", className)}
      {...props}
    />
  )
}
