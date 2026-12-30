import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig(({ command }) => ({
  plugins: [react()],
  // In development Vite adds inline tags; the Go server's policy allows them by this nonce.
  html: command === 'serve' ? { cspNonce: 'dev' } : {},
  build: { assetsInlineLimit: 0, modulePreload: { polyfill: false } },
}))
