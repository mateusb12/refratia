import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// https://vite.dev/config/
// env files are read from frontend/ (the root), never from the repo-root .env, which holds backend secrets.
export default defineConfig({
  root: 'frontend',
  base: '/refratia/',
  plugins: [react()],
})
