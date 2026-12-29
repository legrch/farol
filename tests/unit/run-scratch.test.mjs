import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { expect, it } from "vitest";
import { scratch, reap } from "../support/run-scratch.mjs";

it("reports a leaked fixture by name and removes only its run", async () => {
  const { root, finish } = await scratch(os.tmpdir());
  const second = await scratch(os.tmpdir());
  try {
    fs.mkdirSync(path.join(root, "farol-forgotten"));
    expect(finish).toThrow("farol-forgotten");
    expect(fs.existsSync(root)).toBe(false);
    expect(fs.existsSync(second.root)).toBe(true);
  } finally {
    second.finish();
  }
});

it("requires a finished recorded process and no holders before recovery", async () => {
  const parent = fs.mkdtempSync(path.join(os.tmpdir(), "reap-"));
  try {
    const make = () => fs.mkdtempSync(path.join(parent, "fvt-"));
    const root = make();
    const unknown = make();
    const owner = {
      schema: 1,
      pid: 42,
      pgid: 41,
      start: "Mon Dec 21 01:02:03 2026",
    };
    fs.writeFileSync(path.join(root, ".owner"), JSON.stringify(owner));
    const observe =
      (start, open = []) =>
      () => ({ processes: [{ ...owner, start, command: "test" }], open });
    await reap(parent, () => null);
    await reap(parent, observe(owner.start));
    await reap(parent, observe("another start", [path.join(root, "held")]));
    expect(fs.existsSync(root)).toBe(true);
    await reap(parent, observe("another start"));
    expect(fs.readdirSync(parent)).toEqual([path.basename(unknown)]);
  } finally {
    fs.rmSync(parent, { recursive: true, force: true });
  }
});
