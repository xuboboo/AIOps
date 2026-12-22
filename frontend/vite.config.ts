import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins:[vue()],
  build:{sourcemap:false, chunkSizeWarningLimit:600},
  server:{host:'127.0.0.1'}
})
