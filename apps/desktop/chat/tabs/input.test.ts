import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { removeAgentInput } from "./input";

let root: string;
let directory: string;

const named = (taskId: string) =>
  path.join(
    directory,
    `${createHash("sha256").update(taskId).digest("hex")}.json`,
  );

beforeEach(async () => {
  root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-input-"));
  directory = path.join(root, "product-agent-inputs");
  await fs.mkdir(directory, { mode: 0o700 });
});
afterEach(() => fs.rm(root, { recursive: true, force: true }));

describe("the stored input of an earlier version's Agent", () => {
  it("is removed with its own task and with no other", async () => {
    await fs.writeFile(named("a"), "{}", { mode: 0o600 });
    await fs.writeFile(named("b"), "{}", { mode: 0o600 });
    await removeAgentInput(directory, "a");
    expect(await fs.readdir(directory)).toEqual([path.basename(named("b"))]);
  });

  it("may be missing, and so may its folder", async () => {
    await expect(removeAgentInput(directory, "a")).resolves.toBeUndefined();
    await expect(
      removeAgentInput(path.join(root, "none"), "a"),
    ).resolves.toBeUndefined();
    expect(await fs.readdir(root)).toEqual(["product-agent-inputs"]);
  });

  it("is left where it is a symbolic link, with what it names", async () => {
    const other = path.join(root, "other");
    await fs.writeFile(other, "kept");
    await fs.symlink(other, named("a"));
    await expect(removeAgentInput(directory, "a")).resolves.toBeUndefined();
    expect((await fs.lstat(named("a"))).isSymbolicLink()).toBe(true);
    expect(await fs.readFile(other, "utf8")).toBe("kept");
  });

  it("is left where it has more than one link", async () => {
    const other = path.join(root, "other");
    await fs.writeFile(other, "kept");
    await fs.link(other, named("a"));
    await expect(removeAgentInput(directory, "a")).resolves.toBeUndefined();
    expect((await fs.lstat(named("a"))).nlink).toBe(2);
  });

  it("is left behind a folder that is a symbolic link", async () => {
    await fs.writeFile(named("a"), "{}");
    const link = path.join(root, "link");
    await fs.symlink(directory, link);
    await removeAgentInput(link, "a");
    expect(await fs.readFile(named("a"), "utf8")).toBe("{}");
  });
});
