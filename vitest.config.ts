import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

const lockSeam = fileURLToPath(
  new URL("./apps/desktop/host/lock/open.ts", import.meta.url),
);
const linuxLock = fileURLToPath(
  new URL("./apps/desktop/host/lock/linux.ts", import.meta.url),
);

const electronInstalled = existsSync(
  fileURLToPath(new URL("./node_modules/electron/path.txt", import.meta.url)),
);

export default defineConfig({
  // macOS takes a kernel lock inside `open(2)`; Linux cannot. Tests on Linux
  // resolve the seam to its Linux twin. tests/support/linuxlock.mjs does the
  // same for the plain Node children tests start.
  plugins:
    process.platform === "linux"
      ? [
          {
            name: "farol-linux-lock",
            enforce: "pre" as const,
            async resolveId(source, importer, options) {
              if (!source.endsWith("open.ts")) return null;
              const resolved = await this.resolve(source, importer, {
                ...options,
                skipSelf: true,
              });
              return resolved?.id === lockSeam ? linuxLock : null;
            },
          },
        ]
      : [],
  test: {
    globalSetup: "./tests/support/run-scratch.mjs",
    environment: "node",
    // The electron package downloads its binary on first import when an install
    // skipped it, as Linux checks do. A test must not reach the network, so it
    // gets a path that starts nothing.
    env: electronInstalled
      ? {}
      : { ELECTRON_OVERRIDE_DIST_PATH: "/electron-is-not-installed" },
    // Suites under tests/ plus co-located `name.test.ts(x)` beside source
    // (tooling/test-placement.mjs). Renderer folders need a DOM and run with
    // vitest.renderer.config.ts instead.
    include: [
      "tests/**/*.test.{ts,tsx,mjs}",
      "apps/desktop/**/*.test.{ts,tsx}",
    ],
    exclude: ["tests/renderer/**", "apps/desktop/renderer/**"],
    sequence: { concurrent: false },
    // Bound file-level native helper/compiler fan-out on a shared Mac. Keep
    // product deadlines and coverage gates unchanged; each fixture owns its IO.
    maxWorkers: 2,
    // 23 integration files spawn real processes, helpers or volumes, and none
    // of that fits vitest's 5 s default on a loaded machine. A budget, not an
    // assertion; 30 s still catches a hang.
    testTimeout: 30_000,
    coverage: {
      provider: "v8",
      reportsDirectory: "_output/coverage",
      include: [
        "apps/desktop/host/deadline.ts",
        "apps/desktop/host/lock/**/*.ts",
        "apps/desktop/ipc/configuration/**/*.ts",
        "apps/desktop/ipc/shell/geometry.ts",
        "apps/desktop/engine/bridge/task/settings.ts",
      ],
      exclude: ["apps/desktop/**/*.test.ts"],
      thresholds: {
        lines: 88,
        functions: 88,
        statements: 88,
        branches: 82,
      },
    },
  },
});
