import path from "path"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

// https://vite.dev/config/
export default defineConfig({
  // Absolute asset URLs: the Go server serves nested pages such as /news/<slug>,
  // where relative ones would resolve to /news/assets/*.
  base: '/',
  plugins: [react()],
  server: {
    port: 3000,
    // Same-origin API in dev: the phone-facing ngrok tunnel forwards only
    // this port, so `/api/*` is proxied to the backend on :8080.
    proxy: {
      '/api': 'http://localhost:8080',
    },
  },
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
});
