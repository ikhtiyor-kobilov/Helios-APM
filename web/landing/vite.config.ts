import { defineConfig } from 'vitest/config'

// The landing page is a static bundle: no API, no runtime configuration, and
// no server of its own. It is built here and copied to whatever fronts the
// marketing domain — an object store, a CDN, an nginx in front of the demo —
// which is why every asset path is relative rather than root-absolute.
export default defineConfig({
  base: './',

  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2022',
    assetsDir: 'assets',
    sourcemap: false,
    // One page, one bundle: a second request would cost more than the bytes
    // it saves at this size.
    cssCodeSplit: false,
  },

  server: {
    host: true,
    port: 5174,
    strictPort: true,
  },

  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    css: false,
    restoreMocks: true,
  },
})
