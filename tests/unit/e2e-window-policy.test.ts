import fs from "node:fs";
import path from "node:path";

import { describe, expect, it } from "vitest";

const e2eSource = fs.readFileSync(
  path.resolve("tests/e2e/preview.e2e.mjs"),
  "utf8",
);

describe("the native E2E window policy", () => {
  it("never treats BrowserWindow array order as owned-shell identity", () => {
    expect(e2eSource).not.toMatch(
      /BrowserWindow\.getAllWindows\(\)\s*\[\s*0\s*\]/u,
    );
  });

  it("keeps every application launch hidden", () => {
    expect(e2eSource).toContain('const windowMode = "hidden"');
    expect(e2eSource).toContain("assert.equal(last.visible, false)");
    expect(e2eSource).not.toContain("setFullScreen(true)");
  });
});
