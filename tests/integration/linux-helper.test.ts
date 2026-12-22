import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  NativeReadonlyWorkspace,
  SAFE_OPEN_HELPER,
} from "../../src/modules/computer/infra/native/readonly";
import { approvedRootOf } from "../fixtures/root-identity";

// The stand-in's own logic, on any host: the platform it sees is faked and
// its system call is a recorder. Nothing here is evidence about renameat2.
const standIn = fileURLToPath(
  new URL("../support/linuxhelper.py", import.meta.url),
);
const helper = fileURLToPath(
  new URL("../../resources/native/safe_open.py", import.meta.url),
);
const python = "/usr/bin/python3";
const run = promisify(execFile);
const digest = (value: string | Buffer) =>
  createHash("sha256").update(value).digest("hex");

let root = "";
beforeEach(async () => {
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-stand-in-")),
  );
});
afterEach(async () => {
  await fs.rm(root, { recursive: true, force: true });
});

// Loads the stand-in as a module under the named platform. The imports come
// first so that the faked name never reaches the standard library.
const load = (platform: string) => `
import ctypes, errno, hashlib, json, os, sys, warnings
sys.platform = ${JSON.stringify(platform)}
stand_in = {"__name__": "stand_in"}
path = ${JSON.stringify(standIn)}
exec(compile(open(path, "rb").read(), path, "exec"), stand_in)
`;
const evaluate = (code: string, platform = "linux") =>
  run(python, ["-I", "-S", "-B", "-c", load(platform) + code]);

describe("Linux helper stand-in", () => {
  it("refuses to load on macOS", async () => {
    await expect(evaluate("", "darwin")).rejects.toMatchObject({
      stderr: expect.stringContaining("LINUX_HELPER_STAND_IN_REFUSED"),
    });
  });

  it("pins the helper the application pins", async () => {
    const { stdout } = await evaluate(`print(stand_in["HELPER_SHA256"])`);
    expect(stdout.trim()).toBe(SAFE_OPEN_HELPER.sha256);
    expect(digest(await fs.readFile(helper))).toBe(SAFE_OPEN_HELPER.sha256);
  });

  it("translates each macOS rename flag and refuses any other", async () => {
    const { stdout } = await evaluate(`
calls = []
def record(*arguments):
    calls.append(arguments[4])
    return 0
call = stand_in["renameatx_np"](record)
answers = []
for flags in (2, 4, 16, 0, 6):
    ctypes.set_errno(0)
    answers.append([call(3, b"a", 4, b"b", flags), ctypes.get_errno()])
print(json.dumps([calls, answers, errno.EINVAL]))
`);
    const [calls, answers, invalid] = JSON.parse(stdout);
    // RENAME_EXCHANGE, then RENAME_NOREPLACE.
    expect(calls).toEqual([2, 1]);
    expect(answers).toEqual([
      [0, 0],
      [0, 0],
      [-1, invalid],
      [-1, invalid],
      [-1, invalid],
    ]);
  });

  it("runs no bytes but the pinned helper", async () => {
    const marker = path.join(root, "ran");
    await expect(
      evaluate(
        `stand_in["run"](b"open(${JSON.stringify(marker).replaceAll('"', "'")}, 'w')", None)`,
      ),
    ).rejects.toMatchObject({
      stderr: expect.stringContaining("LINUX_HELPER_DIGEST_MISMATCH"),
    });
    await expect(fs.stat(marker)).rejects.toMatchObject({ code: "ENOENT" });
  });

  it("serves the client's edit from the pinned bytes over the translated exchange", async () => {
    const workspace = path.join(root, "workspace");
    const log = path.join(root, "calls");
    const interpreter = path.join(root, "interpreter.py");
    await fs.mkdir(workspace, { mode: 0o700 });
    await fs.writeFile(path.join(workspace, "README.md"), "before\n", {
      mode: 0o600,
    });
    // The fake exchanges with three plain renames: enough for the helper to
    // verify what it displaced, and not atomic.
    await fs.writeFile(
      interpreter,
      `#!${python} -IBS
${load("linux")}
def fake(from_dir, from_name, to_dir, to_name, flags):
    with open(${JSON.stringify(log)}, "a") as calls:
        calls.write(json.dumps([from_name.decode(), to_name.decode(), flags]) + "\\n")
    os.rename(from_name, b"held", src_dir_fd=from_dir, dst_dir_fd=from_dir)
    os.rename(to_name, from_name, src_dir_fd=to_dir, dst_dir_fd=from_dir)
    os.rename(b"held", to_name, src_dir_fd=from_dir, dst_dir_fd=to_dir)
    return 0
stand_in["run"](sys.stdin.buffer.read(), fake)
`,
      { mode: 0o700 },
    );
    const native = new NativeReadonlyWorkspace({
      helperPath: helper,
      helper: SAFE_OPEN_HELPER,
      attestInterpreter: async () => interpreter,
    });

    await expect(
      native.mutate({
        workspace: {
          workspaceId: "stand-in",
          root: workspace,
          approvedRoot: approvedRootOf(workspace),
          deniedPaths: [],
          writeDeniedPaths: [],
        },
        operation: {
          kind: "workspace.edit",
          relativePath: "README.md",
          expectedSha256: digest("before\n"),
          edits: [{ oldText: "before", newText: "after" }],
        },
      }),
    ).resolves.toMatchObject({
      ok: true,
      value: { afterSha256: digest("after\n") },
    });
    expect(await fs.readFile(path.join(workspace, "README.md"), "utf8")).toBe(
      "after\n",
    );
    expect((await fs.readFile(log, "utf8")).trim()).toBe(
      JSON.stringify(["staged", "README.md", 2]).replaceAll(",", ", "),
    );
    expect(await fs.readdir(workspace)).toEqual(["README.md"]);
  });
});
