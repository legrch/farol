import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { expect, it } from "vitest";
import { scratch } from "../support/run-scratch.mjs";

it("reports a leaked fixture by name and removes only its run", () => {
  const { root, finish } = scratch(os.tmpdir());
  const second = scratch(os.tmpdir());
  try {
    fs.mkdirSync(path.join(root, "farol-forgotten"));
    expect(finish).toThrow("farol-forgotten");
    expect(fs.existsSync(root)).toBe(false);
    expect(fs.existsSync(second.root)).toBe(true);
  } finally {
    second.finish();
  }
});

it("keeps a folder that took the place of its own", () => {
  const { root, finish } = scratch(os.tmpdir());
  const moved = `${root}-moved`;
  fs.renameSync(root, moved);
  fs.mkdirSync(root);
  try {
    expect(finish).toThrow("replaced");
    expect(fs.existsSync(root)).toBe(true);
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
    fs.rmSync(moved, { recursive: true, force: true });
  }
});
