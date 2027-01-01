import { resolve } from 'node:path';
import { defineConfig } from 'vite';
import { docsPlugin } from './docs-src/plugin.js';

export default defineConfig({
  base: '/',
  plugins: [docsPlugin()],
  server: {
    fs: {
      allow: [resolve(__dirname, '..')],
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
});
