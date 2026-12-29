import { defineConfig } from "vitest/config";
export default defineConfig({
  test: {
    globalSetup: "./tests/support/run-scratch.mjs",
    environment: "jsdom",
    maxWorkers: 2,
    include: [
      "tests/renderer/**/*.test.{ts,tsx}",
      "apps/desktop/renderer/**/*.test.{ts,tsx}",
    ],
    sequence: { concurrent: false },
    coverage: {
      provider: "v8",
      reportsDirectory: "_output/coverage/renderer",
      include: ["apps/desktop/renderer/**/*.{ts,tsx}"],
      exclude: [
        "apps/desktop/renderer/contract/**",
        "apps/desktop/renderer/window/entry.tsx",
        "apps/desktop/renderer/**/*.test.{ts,tsx}",
      ],
      thresholds: { lines: 75, statements: 75, functions: 75, branches: 65 },
    },
  },
});
