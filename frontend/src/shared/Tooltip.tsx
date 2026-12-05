import type { ReactNode } from 'react'

// CSS-only hover/focus tooltip. Disabled children get pointer-events:none so the hover lands on the wrapper
// (disabled buttons swallow mouse events in some browsers).
export default function Tooltip({ text, children }: { text: string; children: ReactNode }) {
  if (!text) return <>{children}</>
  return (
    <span className="group relative inline-flex [&>*:disabled]:pointer-events-none" tabIndex={0}>
      {children}
      <span
        className="pointer-events-none absolute right-0 top-full z-20 mt-2 w-max max-w-xs rounded-lg border border-border bg-surface px-3 py-2 text-xs font-medium text-text-primary opacity-0 shadow-lg transition-opacity group-hover:opacity-100 group-focus:opacity-100"
        role="tooltip"
      >
        {text}
      </span>
    </span>
  )
}
