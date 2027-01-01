import nativeToolchain from "../../tooling/native-toolchain.json" with { type: "json" };
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  assertLauncherDeclaration,
  LAUNCHER_ENTRY,
  LAUNCHER_PATH,
  SCRIPT_LAUNCHER,
  embedLauncher,
  isDeclaredLauncher,
  launcherChoice,
  packagedManifest,
  readLauncher,
} from "../../tooling/native-launcher.mjs";

const program = Buffer.alloc(128);
program.writeUInt32LE(0xfeedfacf, 0);
program.writeUInt32LE(0x0100000c, 4);
program.writeUInt32LE(2, 12);
const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");
const declared = (bytes = program) => ({
  path: LAUNCHER_PATH,
  nativeToolchain,
  size: bytes.length,
  sha256: sha256(bytes),
});

let root;
beforeEach(async () => {
  root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-native-launcher-"));
});
afterEach(() => fs.rm(root, { recursive: true, force: true }));

describe("the packaged app's launcher", () => {
  it("is the script that released copies expect, unless the command asks", () => {
    expect(sha256(SCRIPT_LAUNCHER)).toBe(
      "52a513ea98d0c42a075f737bf90d019ae2ac7b1ffd944f67c235b10fe3ca8b66",
    );
    expect(launcherChoice([])).toEqual({ native: false, rest: [] });
    expect(launcherChoice(["--go-inputs=/x"])).toEqual({
      native: false,
      rest: ["--go-inputs=/x"],
    });
    expect(launcherChoice(["--launcher=native", "--go-inputs=/x"])).toEqual({
      native: true,
      rest: ["--go-inputs=/x"],
    });
  });

  it.each([
    [["--launcher=script"]],
    [["--launcher="]],
    [["--launcher=native", "--launcher=native"]],
  ])("refuses the choice %j", (arguments_) => {
    expect(() => launcherChoice(arguments_)).toThrow(
      "LAUNCHER_ARGUMENT_INVALID",
    );
  });

  it("allows room for the Cocoa launcher with runtime-loaded Sparkle", () => {
    const limit = 32 * 1024 * 1024;
    expect(assertLauncherDeclaration({ ...declared(), size: limit }).size).toBe(
      limit,
    );
    expect(() =>
      assertLauncherDeclaration({ ...declared(), size: limit + 1 }),
    ).toThrow("NATIVE_LAUNCHER_INVALID");
  });

  it("is kept beside the build and read back as declared", async () => {
    const compiled = path.join(root, "compiled");
    await fs.writeFile(compiled, program);
    const declaration = await embedLauncher(root, {
      ...declared(),
      path: compiled,
      entry: LAUNCHER_ENTRY,
    });
    expect(declaration).toEqual(declared());
    expect(await readLauncher(root, declaration)).toEqual(program);
    await fs.appendFile(path.join(root, "launcher/Farol"), "x");
    await expect(readLauncher(root, declaration)).rejects.toThrow(
      "NATIVE_LAUNCHER_INVALID",
    );
  });

  it("requires a complete, closed native identity and enforces approval for updates", () => {
    for (const invalid of [
      undefined,
      null,
      {},
      { ...nativeToolchain, extra: true },
      { ...nativeToolchain, ldSha256: "bad" },
      { ...nativeToolchain, sdkBuild: 123 },
      { ...nativeToolchain, clang: "clang" },
    ]) {
      expect(() =>
        assertLauncherDeclaration({ ...declared(), nativeToolchain: invalid }),
      ).toThrow("NATIVE_TOOLCHAIN_INVALID");
    }
    const manifest = {
      launcher: {
        ...declared(),
        nativeToolchain: { ...nativeToolchain, clangSha256: "a".repeat(64) },
      },
    };
    expect(packagedManifest(manifest, true)).toEqual(manifest);
    expect(() => packagedManifest(manifest, true, {})).toThrow(
      "NATIVE_TOOLCHAIN_UNAPPROVED",
    );
  });

  it("is named by a package only when the package has it", () => {
    const manifest = { schema: 4, launcher: declared(), entries: [] };
    expect(packagedManifest(manifest, false)).toEqual({
      schema: 4,
      entries: [],
    });
    expect(packagedManifest(manifest, true)).toEqual(manifest);
  });

  it("is only an arm64 program with exactly the declared bytes", () => {
    expect(isDeclaredLauncher(program, declared())).toBe(true);
    const script = Buffer.from(SCRIPT_LAUNCHER);
    expect(isDeclaredLauncher(script, declared(script))).toBe(false);
    expect(isDeclaredLauncher(script, declared())).toBe(false);
    for (const change of [
      { path: "Contents/MacOS/Other" },
      { sha256: "0" },
      { size: 1 },
      { extra: true },
    ])
      expect(() =>
        isDeclaredLauncher(program, { ...declared(), ...change }),
      ).toThrow("NATIVE_LAUNCHER_INVALID");
    expect(() => isDeclaredLauncher(program, undefined)).toThrow(
      "NATIVE_LAUNCHER_INVALID",
    );
  });
});
