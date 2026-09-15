import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

// The console ships inside the Go binary: `make console` copies dist/ into
// cmd/helios/webdist and the API process serves it, mounting the API under
// /api/ on the same origin. Every asset URL is therefore root-relative, and the
// dev server proxies /api to a `helios serve` running on the host so the app
// behaves the same in both.
export default defineConfig({
  plugins: [react()],

  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2022',
    // Bundles are served with an immutable cache keyed on these hashes.
    assetsDir: 'assets',
    sourcemap: false,
    chunkSizeWarningLimit: 900,
  },

  server: {
    host: true,
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': {
        target: process.env.HELIOS_API_URL ?? 'http://127.0.0.1:8080',
        changeOrigin: false,
      },
    },
  },

  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: false,
    restoreMocks: true,
    // Longer than the fifteen seconds Testing Library waits for a query, on
    // purpose: at the same value the test times out first and reports a
    // timeout instead of the assertion that was still waiting. A render here
    // is the whole app plus two stubbed requests, and since the routes became
    // `lazy` imports it is also Vite transforming that route's module while
    // the workers run in parallel. On a loaded machine that is genuinely slow
    // rather than broken.
    testTimeout: 40000,
    hookTimeout: 40000,
  },
})
