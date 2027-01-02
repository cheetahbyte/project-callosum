import { fileURLToPath } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { envStyle } from 'env.style/vite'
import { defineConfig, type ServerOptions } from 'vite'

function live(): ServerOptions {
  const { CALLOSUM_WEB_URL: target = 'http://127.0.0.1:8787' } = process.env
  return {
    cors: false,
    proxy: {
      '/api': {
        target,
        changeOrigin: true,
        configure: proxy => proxy.on('proxyRes', (upstream, _, response) => {
          upstream.on('close', () => { if (!upstream.complete) response.destroy() })
        }),
      },
    },
  }
}

export default defineConfig(({ command, mode }) => ({
  plugins: [react(), tailwindcss(), envStyle()],
  cacheDir: mode === 'live' ? 'node_modules/.vite-live' : undefined,
  optimizeDeps: { exclude: ['@orbiq-one/bot-mascot'] },
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: command === 'serve' && mode === 'live' ? live() : undefined,
}))
