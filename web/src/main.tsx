import { createRoot } from 'react-dom/client'
import { restoreTheme } from '@/lib/theme'
import { App } from '@/app'
import './style.css'

restoreTheme()
createRoot(document.getElementById('root')!).render(<App />)
