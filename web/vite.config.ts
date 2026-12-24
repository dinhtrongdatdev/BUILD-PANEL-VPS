import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// The Go binary embeds ../internal/webui/dist and serves it under a strict
// CSP (script-src 'self', style-src 'self'), so the build must stay free of
// inline scripts and styles: everything is emitted as files under /assets/.
export default defineConfig({
  base: '/',
  plugins: [vue()],
  define: {
    __VUE_OPTIONS_API__: false,
    __VUE_PROD_DEVTOOLS__: false,
    __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: false,
  },
  build: {
    outDir: '../internal/webui/dist',
    // scripts/clean-dist.mjs (npm "prebuild") empties the directory but keeps .keep
    emptyOutDir: false,
    sourcemap: false,
    modulePreload: { polyfill: false },
  },
  server: {
    // the API documentation is imported from ../docs
    fs: { allow: ['.', '../docs'] },
    proxy: {
      '/api': { target: 'http://127.0.0.1:8787', changeOrigin: false },
    },
  },
})
