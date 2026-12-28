import { defineConfig } from "vitest/config";
export default defineConfig({
  test: {
    environment: "jsdom",
    maxWorkers: 2,
    include: [
      "tests/renderer/**/*.test.{ts,tsx}",
      "src/ui/renderer/**/*.test.{ts,tsx}",
      "apps/desktop/renderer/**/*.test.{ts,tsx}",
    ],
    sequence: { concurrent: false },
    coverage: {
      provider: "v8",
      reportsDirectory: "_output/coverage/renderer",
      include: [
        "src/ui/renderer/**/*.{ts,tsx}",
        "apps/desktop/renderer/**/*.{ts,tsx}",
      ],
      exclude: [
        "apps/desktop/renderer/contract/**",
        "src/ui/renderer/entry.tsx",
        "src/ui/renderer/**/*.test.{ts,tsx}",
        "apps/desktop/renderer/**/*.test.{ts,tsx}",
      ],
      thresholds: { lines: 75, statements: 75, functions: 75, branches: 65 },
    },
  },
});
