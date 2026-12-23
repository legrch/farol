// Co-located tests sit beside production source. This proves none of them is
// part of a build input graph or a packaged entry. The bundle table mirrors the
// production entry points in tooling/build.mjs; the build itself refuses a
// test input through the same assertNotTestInput guard in readBuildInput.
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";
import { describe, expect, it } from "vitest";
import {
  BUILD_ENTRIES,
  verifyAbsentIntegrations,
} from "../../tooling/build-contract.mjs";
import {
  assertNotTestInput,
  isColocatedTest,
  isTestSource,
} from "../../tooling/test-placement.mjs";

const root = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../..",
);
const subject = "apps/desktop/host/paths.ts";
const colocated = "apps/desktop/host/paths.test.ts";

const node = { platform: "node", format: "cjs" };
const bundles = [
  [
    "src/apps/desktop/desktop-entry.ts",
    { ...node, external: ["electron", "original-fs"] },
  ],
  ["src/apps/runtime/main.ts", { ...node, external: ["electron"] }],
  ["apps/desktop/computer-mcp/main.ts", node],
  ["src/apps/desktop/preload.ts", { ...node, external: ["electron"] }],
  [
    "src/ui/renderer/entry.tsx",
    { platform: "browser", format: "iife", jsx: "automatic" },
  ],
];

async function inputsOf(entry, options) {
  const result = await build({
    absWorkingDir: root,
    entryPoints: [entry],
    bundle: true,
    write: false,
    metafile: true,
    logLevel: "silent",
    target: "es2022",
    ...options,
  });
  return Object.keys(result.metafile.inputs);
}

describe("co-located tests never reach the build", () => {
  it("names the subject and its test the way the placement rule does", () => {
    expect(isColocatedTest(colocated)).toBe(true);
    expect(isTestSource(subject)).toBe(false);
  });

  it.each([
    colocated,
    "src/ui/renderer/view.test.tsx",
    "src/modules/chat/domain/turn.test.mts",
    "tests/unit/anything.test.mjs",
  ])("the build input guard refuses %s", (file) => {
    expect(() => assertNotTestInput(file)).toThrow(
      `BUILD_INPUT_TEST_SOURCE:${file}`,
    );
  });

  it.each([
    subject,
    "src/ui/renderer/entry.tsx",
    "tooling/update-slot.mjs",
    "node_modules/zod/v4/core/test.test.js",
  ])("the build input guard admits %s", (file) => {
    expect(() => assertNotTestInput(file)).not.toThrow();
  });

  it.each(bundles)(
    "the %s bundle graph holds no test file",
    async (entry, options) => {
      const inputs = await inputsOf(entry, options);
      expect(inputs.length).toBeGreaterThan(0);
      for (const input of inputs)
        expect(() => assertNotTestInput(input)).not.toThrow();
      // tests/support holds no test-named file, so the rule above misses it:
      // its stand-ins (the Linux lock and helper) are for tests alone.
      expect(inputs.filter((input) => input.startsWith("tests/"))).toEqual([]);
    },
  );

  it("bundles the moved subject while its co-located test stays out", async () => {
    const [entry, options] = bundles[0];
    const inputs = await inputsOf(entry, options);
    expect(inputs).toContain(subject);
    expect(inputs).not.toContain(colocated);
  });

  it("packages no test-named entry", () => {
    expect(BUILD_ENTRIES.filter(isTestSource)).toEqual([]);
  });
});

// The application takes its locks with `open(2)`; the Linux stand-in exists
// for tests only and reaches a bundle only if somebody substitutes it.
describe("the Linux lock never reaches the application", () => {
  const seam = path.join(root, "src/pkg/lock/open.ts");
  const linux = path.join(root, "src/pkg/lock/linux.ts");
  const substituted = {
    name: "substitute",
    setup(bundle) {
      bundle.onResolve({ filter: /open\.ts$/ }, ({ path: file, resolveDir }) =>
        path.resolve(resolveDir, file) === seam ? { path: linux } : null,
      );
    },
  };

  // `output` is the name the build gives this bundle: the policy has to read
  // that file, not only the main one.
  async function judge(entry, output, options, plugins) {
    const result = await build({
      absWorkingDir: root,
      entryPoints: [entry],
      bundle: true,
      write: false,
      metafile: true,
      logLevel: "silent",
      target: "node24",
      plugins,
      ...options,
    });
    const directory = await fs.mkdtemp(
      path.join(os.tmpdir(), "farol-lock-bundle-"),
    );
    try {
      // The policy reads all of its entries; the others are empty here.
      for (const name of [
        "computer-mcp.cjs",
        "main.cjs",
        "preload.cjs",
        "runtime.cjs",
        "shell.js",
      ])
        await fs.writeFile(
          path.join(directory, name),
          name === output ? result.outputFiles[0].text : "",
        );
      const verdict = await verifyAbsentIntegrations(directory).then(
        () => "accepted",
        (error) => error.message,
      );
      return { verdict, inputs: Object.keys(result.metafile.inputs) };
    } finally {
      await fs.rm(directory, { recursive: true, force: true });
    }
  }

  const main = [
    "src/apps/desktop/desktop-entry.ts",
    "main.cjs",
    { ...node, external: ["electron", "original-fs"] },
  ];
  const connector = [
    "apps/desktop/computer-mcp/main.ts",
    "computer-mcp.cjs",
    node,
  ];

  // Each bundle that takes a lock: it proves the macOS one and the refusal.
  it.each([main])(
    "builds %s as %s with the macOS lock alone",
    async (entry, output, options) => {
      const { verdict, inputs } = await judge(entry, output, options, []);
      expect(inputs).toContain("src/pkg/lock/darwin.ts");
      expect(inputs).not.toContain("src/pkg/lock/linux.ts");
      expect(verdict).toBe("accepted");
    },
  );

  it.each([main])(
    "refuses %s as %s built with the Linux lock substituted",
    async (entry, output, options) => {
      const { verdict, inputs } = await judge(entry, output, options, [
        substituted,
      ]);
      expect(inputs).toContain("src/pkg/lock/linux.ts");
      expect(verdict).toBe(
        `BUILD_FORBIDDEN_INTEGRATION:${output}:FAROL_LINUX_LOCK`,
      );
    },
  );

  // The connector's locks are the core's, so its bundle takes neither lock.
  it("builds computer-mcp.cjs with no lock of its own", async () => {
    const [entry, output, options] = connector;
    const { verdict, inputs } = await judge(entry, output, options, []);
    expect(inputs).not.toContain("src/pkg/lock/darwin.ts");
    expect(inputs).not.toContain("src/pkg/lock/linux.ts");
    expect(verdict).toBe("accepted");
  });
});
