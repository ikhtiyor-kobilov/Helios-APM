import { defineConfig } from 'vite'

// The browser agent as one self-starting script (src/rum/agent/standalone.ts),
// for any site to load with a <script> tag: dist/rum/helios-rum.js, served by
// the console image at /rum/helios-rum.js. Built after the app, into its dist,
// without emptying it. No content hash: the URL is what sites paste.
export default defineConfig({
  build: {
    outDir: 'dist/rum',
    emptyOutDir: false,
    target: 'es2020',
    sourcemap: false,
    lib: {
      entry: 'src/rum/agent/standalone.ts',
      name: 'HeliosRumAgent',
      formats: ['iife'],
      fileName: () => 'helios-rum.js',
    },
  },
})
