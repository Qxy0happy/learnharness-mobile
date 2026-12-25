import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { playwright } from "@vitest/browser-playwright";

export default defineConfig({
  optimizeDeps: {
    include: [
      "@wailsio/runtime",
      "@testing-library/user-event",
      "@testing-library/react",
      "@testing-library/jest-dom/vitest",
      "react",
      "react/jsx-runtime",
      "react-dom/client",
    ],
  },
  plugins: [react(), tailwindcss()],
  test: {
    browser: {
      enabled: true,
      provider: playwright(),
      headless: true,
      viewport: { width: 390, height: 844 },
      instances: [{ browser: "chromium" }],
    },
    include: ["src/**/*.test.{ts,tsx}"],
    setupFiles: ["./src/test/setup.ts"],
  },
});
