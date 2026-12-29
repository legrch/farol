import { describe, it, expect } from "vitest";
import { coreTestSteps } from "../../tooling/core-test-plan.mjs";

describe("preserved public core command chain", () => {
  it("preserves full race coverage with bounded package concurrency, command order", () => {
    expect(
      coreTestSteps({ node: "node", go: "go" }).map(
        ({ executable, args, cwd }) => [executable, args, cwd ?? "."],
      ),
    ).toEqual([
      ["node", ["tooling/generate-desktop-wire.mjs", "--check"], "."],
      ["node", ["tooling/check-go-architecture.mjs"], "."],
      ["node", ["tooling/check-architecture.mjs"], "."],
      ["go", ["test", "-p=2", "-race", "-timeout=20m", "./..."], "."],
      ["go", ["vet", "./..."], "."],
      ["node", ["tooling/check-ingress-native.mjs"], "."],
      [
        "node",
        [
          "node_modules/vitest/vitest.mjs",
          "run",
          "tests/contract/desktop-wire.test.ts",
          "tests/architecture/go-architecture.test.ts",
          "tests/architecture/ts-architecture.test.ts",
        ],
        ".",
      ],
      [
        "node",
        [
          "node_modules/typescript/bin/tsc",
          "--noEmit",
          "--project",
          "tooling/tsconfig.desktop-core.json",
        ],
        ".",
      ],
      ["node", ["node_modules/typescript/bin/tsc", "--noEmit"], "."],
    ]);
  });
});
