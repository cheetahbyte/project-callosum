import { HeadContent, Scripts, createRootRoute } from '@tanstack/react-router'
import type { ReactNode } from 'react'
import css from '../styles.css?url'

export const Route = createRootRoute({
  head: () => ({
    meta: [
      { charSet: 'utf-8' },
      { name: 'viewport', content: 'width=device-width, initial-scale=1' },
      { title: 'Callosum: agents you can talk to while they work' },
      { name: 'description', content: 'Callosum runs coding agents and long-lived assistants on your own machines. Ask a question mid-run, change the plan, and see exactly what happened.' },
      { name: 'theme-color', content: '#eef0f3' },
    ],
    links: [
      { rel: 'stylesheet', href: css },
      { rel: 'icon', href: '/mark.svg', type: 'image/svg+xml' },
    ],
  }),
  shellComponent: Document,
})

function Document({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <head><HeadContent /></head>
      <body>{children}<Scripts /></body>
    </html>
  )
}
