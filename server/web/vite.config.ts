import { defineConfig } from "vite";
export default defineConfig({
  build: { target: "safari15" },
  server: { proxy: { "/api": "http://127.0.0.1:8080" } },
});
