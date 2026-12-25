import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// The launchers refuse a helper whose bytes changed, a comment included. Their
// own tests need macOS; this one reads the bytes and starts nothing.
const tooling = new URL("../../tooling/", import.meta.url);
const digest = (name) =>
  createHash("sha256")
    .update(readFileSync(new URL(name, tooling)))
    .digest("hex");
const pin = (launcher, constant) => {
  const source = readFileSync(new URL(launcher, tooling), "utf8");
  const pins = [
    ...source.matchAll(
      new RegExp(`^const ${constant} =\\s+"([0-9a-f]{64})";$`, "gm"),
    ),
  ];
  expect(pins, `${constant} of ${launcher}`).toHaveLength(1);
  return pins[0][1];
};

describe("pinned Python helpers", () => {
  it.each([
    ["closed-preview-repair.mjs", "HELPER_SHA256", "closed-preview-repair.py"],
    [
      "retire-preview-install.mjs",
      "HELPER_SHA256",
      "retire-preview-install.py",
    ],
    [
      "retire-preview-install.mjs",
      "LIBRARY_SHA256",
      "closed-preview-repair.py",
    ],
    [
      "replace-installed-preview.mjs",
      "HELPER_SHA256",
      "replace-installed-preview.py",
    ],
    ["replace-installed-preview.mjs", "LIBRARY_SHA256", "promotion-apply.py"],
    ["promotion-apply.mjs", "HELPER_SHA256", "promotion-apply.py"],
  ])("%s names the bytes in %s of %s", (launcher, constant, helper) => {
    expect(digest(helper)).toBe(pin(launcher, constant));
  });
});
