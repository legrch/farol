import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  claimTemporary,
  releaseTemporary,
  sweepTemporaries,
  takeEach,
} from "./temporary";

const DIED = "0f8fad5b-d9cb-469f-a165-70867728950e";
let root: string;
let target: string;

beforeEach(async () => {
  root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-temporary-"));
  target = path.join(root, "config.toml");
});
afterEach(() => fs.rm(root, { recursive: true, force: true }));

async function leave(name: string, secondsAgo = 61) {
  const file = path.join(root, name);
  await fs.writeFile(file, "secret", { mode: 0o600 });
  const then = Date.now() / 1000 - secondsAgo;
  await fs.utimes(file, then, then);
}

describe("the temporaries of an atomic write", () => {
  it("are removed under exactly their own names, a link being neither followed nor removed", async () => {
    await leave("outside");
    const link = `.config.toml.${DIED.replace("0f", "1f")}.tmp`;
    await fs.symlink(path.join(root, "outside"), path.join(root, link));
    const others = [
      `.config.toml.${DIED}.tmp.bak`,
      `.config.toml.${DIED.toUpperCase()}.tmp`,
      ".config.toml.tmp",
      `.other.toml.${DIED}.tmp`,
    ];
    for (const name of others) await leave(name);
    await leave(`.config.toml.${DIED}.tmp`);
    await sweepTemporaries(target);
    expect((await fs.readdir(root)).sort()).toEqual(
      [...others, link, "outside"].sort(),
    );
    expect(await fs.readFile(path.join(root, "outside"), "utf8")).toBe(
      "secret",
    );
  });

  it("leave a young one of another process, and say so", async () => {
    const name = `.config.toml.${DIED}.tmp`;
    await leave(name, 0);
    await expect(sweepTemporaries(target)).rejects.toThrow(
      "may still be in use",
    );
    expect(await fs.readdir(root)).toEqual([name]);
  });

  it("leave what this process is writing until it is released", async () => {
    const claimed = [claimTemporary(target), claimTemporary(target)];
    expect(new Set(claimed).size).toBe(2);
    for (const file of claimed) await leave(path.basename(file));
    await sweepTemporaries(target);
    expect((await fs.readdir(root)).length).toBe(2);
    for (const file of claimed) await releaseTemporary(file);
    expect(await fs.readdir(root)).toEqual([]);
  });

  it("need no folder", async () => {
    await expect(
      sweepTemporaries(path.join(root, "none", "config.toml")),
    ).resolves.toBeUndefined();
  });

  it("are each looked at, and the first failure is thrown", async () => {
    const did: string[] = [];
    await expect(
      takeEach([
        async () => {
          throw new Error("first");
        },
        async () => void did.push("second"),
        async () => {
          throw new Error("third");
        },
      ]),
    ).rejects.toThrow("first");
    expect(did).toEqual(["second"]);
  });
});
