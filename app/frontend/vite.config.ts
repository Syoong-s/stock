import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// Restrict production assets to the embedded Wails origin. The development
// proxy connects exclusively to the isolated fake-provider test server.
export default defineConfig({
  plugins: [
    react(),
    {
      name: 'desktop-csp',
      apply: 'build',
      transformIndexHtml(html) {
        const policy =
          "default-src 'self'; connect-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; object-src 'none'; frame-src 'none'; form-action 'none'"
        return html.replace('<head>', `<head><meta http-equiv="Content-Security-Policy" content="${policy}">`)
      },
    },
  ],
  server: { port: 5173, strictPort: true, proxy: { '/__preview': 'http://127.0.0.1:38192' } },
  build: { target: 'chrome114', sourcemap: false },
})
