import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createRoot } from 'react-dom/client'
import { restoreTheme } from '@/lib/theme'
import { App } from '@/app'
import './style.css'

const client = new QueryClient({ defaultOptions: { queries: { networkMode: 'always' } } })

restoreTheme()
createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={client}><App /></QueryClientProvider>,
)
