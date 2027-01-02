import fs from "node:fs";
import { describe, expect, it } from "vitest";

const runtimeStatus = fs.readFileSync(
  "apps/desktop/host/runtime/status.ts",
  "utf8",
);

describe("main process and renderer wiring", () => {
  it("publishes whether the Git checks exist", () => {
    expect(runtimeStatus.replace(/\s+/gu, " ")).toContain(
      "gitVerificationAvailable: compiledGoCore === null",
    );
    // The status step still lends the compiled declaration it reads that from.
    expect(
      fs
        .readFileSync("apps/desktop/boot/window/status.ts", "utf8")
        .replace(/\s+/gu, " "),
    ).toContain(
      "compiledGoCore: base.declarations.compiledGoCore, WORKSPACE_EDIT_ACK_HOLD_ENV,",
    );
  });
});
