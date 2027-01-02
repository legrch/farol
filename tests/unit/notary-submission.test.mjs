import { writeFileSync } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { submit } from "../../tooling/notary-submission.mjs";

let root;
let file;
beforeEach(async () => {
  root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-notary-submission-"));
  file = path.join(root, "signing.notary.json");
});
afterEach(() => fs.rm(root, { recursive: true, force: true }));

describe("a submission whose record is claimed and then refused", () => {
  async function refused(claimed) {
    const calls = [];
    await expect(
      submit({
        run: (tool, args) => {
          calls.push(tool);
          writeFileSync(args.at(-1), "archive");
          return { status: 0, stdout: "", stderr: "" };
        },
        file,
        scratch: root,
        app: root,
        profile: "profile",
        team: "TESTTEAM01",
        source: "a".repeat(64),
        tree: "b".repeat(64),
        admit: async () => {},
        claimed,
      }),
    ).rejects.toThrow("REFUSED");
    expect(calls).toEqual(["ditto"]);
  }

  it("removes its own record, which was claimed before the question", async () => {
    let seen;
    await refused(async () => {
      seen = JSON.parse(await fs.readFile(file, "utf8"));
      throw new Error("REFUSED");
    });
    expect(seen).toMatchObject({ state: "submitting", submissionId: null });
    await expect(fs.lstat(file)).rejects.toMatchObject({ code: "ENOENT" });
  });

  it("leaves a record that is no longer its own", async () => {
    await refused(async () => {
      await fs.writeFile(file, "of another run");
      throw new Error("REFUSED");
    });
    expect(await fs.readFile(file, "utf8")).toBe("of another run");
  });
});
