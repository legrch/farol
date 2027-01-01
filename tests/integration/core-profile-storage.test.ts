import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { refuseProfileNewerThanBuild } from "../../apps/desktop/engine/bridge/release/storage.ts";

// Real disposable private filesystem only. These tests launch no Go backend,
// browser or provider: they cover the desktop's read-only looks at a profile.
const roots: string[] = [];
function fixture() {
  if (process.platform !== "darwin" && process.platform !== "linux")
    throw new Error("PROFILE_TEST_PLATFORM_REQUIRED");
  const root = fs.realpathSync(
    fs.mkdtempSync(path.join(os.tmpdir(), "farol-profile-storage-")),
  );
  fs.chmodSync(root, 0o700);
  roots.push(root);
  return root;
}
afterEach(() => {
  for (const root of roots.splice(0)) fs.rmSync(root, { recursive: true });
});
describe("early newer-profile probe on a real filesystem", () => {
  const profile = (root: string, content: string | Buffer): string => {
    const goCore = path.join(root, "go-core");
    fs.mkdirSync(goCore, { mode: 0o700 });
    fs.writeFileSync(path.join(goCore, "profile.json"), content, {
      mode: 0o600,
    });
    return goCore;
  };
  const snapshot = (root: string): string =>
    JSON.stringify(
      fs
        .readdirSync(root, { recursive: true })
        .sort()
        .map((name) => String(name)),
    );
  it("refuses a 4,100-digit newer schema and writes nothing", () => {
    const root = fixture();
    profile(
      root,
      JSON.stringify({ schema: `farol-native-profile/9${"0".repeat(4099)}` }),
    );
    // The marker is over the full check's maximum, so the size rule answers first.
    expect(() => refuseProfileNewerThanBuild(root)).toThrow(
      expect.objectContaining({ code: "native_profile_storage_invalid" }),
    );
    const small = fixture();
    profile(
      small,
      JSON.stringify({ schema: `farol-native-profile/9${"0".repeat(3000)}` }),
    );
    const before = snapshot(small);
    expect(() => refuseProfileNewerThanBuild(small)).toThrow(
      expect.objectContaining({
        state: "refused",
        code: "FAROL_PROFILE_NEWER_THAN_BUILD",
      }),
    );
    expect(snapshot(small)).toBe(before);
  });
  it("refuses an oversized marker early with the generic code, not silently", () => {
    const root = fixture();
    profile(root, Buffer.alloc(4097, 32));
    expect(() => refuseProfileNewerThanBuild(root)).toThrow(
      expect.objectContaining({ code: "native_profile_storage_invalid" }),
    );
  });
  it("accepts a marker at exactly the maximum size", () => {
    const root = fixture();
    const body = JSON.stringify({ schema: "farol-native-profile/2" });
    profile(root, body + " ".repeat(4096 - body.length));
    expect(() => refuseProfileNewerThanBuild(root)).not.toThrow();
  });
  it("returns promptly for a FIFO with no writer and does not trust it", () => {
    const root = fixture();
    const goCore = path.join(root, "go-core");
    fs.mkdirSync(goCore, { mode: 0o700 });
    execFileSync("/usr/bin/mkfifo", [path.join(goCore, "profile.json")]);
    // A child process with a timeout: a regression that blocks on the FIFO
    // fails this test instead of hanging the worker.
    const bundle = path.join(root, "probe.cjs");
    execFileSync(
      path.resolve("node_modules/.bin/esbuild"),
      [
        path.resolve("apps/desktop/engine/bridge/release/storage.ts"),
        "--bundle",
        "--platform=node",
        "--format=cjs",
        "--external:electron",
        `--outfile=${bundle}`,
        "--log-level=error",
      ],
      { timeout: 30000 },
    );
    const out = execFileSync(
      process.execPath,
      [
        "-e",
        `require(${JSON.stringify(bundle)}).refuseProfileNewerThanBuild(process.argv[1]); console.log("returned")`,
        root,
      ],
      { timeout: 10000, encoding: "utf8" },
    );
    expect(out.trim()).toBe("returned");
  });
  it("still refuses a newer marker when the directories are not private", () => {
    const root = fixture();
    const goCore = profile(
      root,
      JSON.stringify({ schema: "farol-native-profile/3" }),
    );
    fs.chmodSync(root, 0o755);
    fs.chmodSync(goCore, 0o755);
    expect(() => refuseProfileNewerThanBuild(root)).toThrow(
      expect.objectContaining({ code: "FAROL_PROFILE_NEWER_THAN_BUILD" }),
    );
  });
  it("does not trust a symlinked go-core directory", () => {
    const root = fixture();
    const other = fixture();
    profile(other, JSON.stringify({ schema: "farol-native-profile/3" }));
    fs.symlinkSync(path.join(other, "go-core"), path.join(root, "go-core"));
    expect(() => refuseProfileNewerThanBuild(root)).not.toThrow();
  });
  it("does not follow a symlinked profile.json", () => {
    const root = fixture();
    const other = fixture();
    const target = path.join(other, "profile.json");
    fs.writeFileSync(
      target,
      JSON.stringify({ schema: "farol-native-profile/3" }),
      { mode: 0o600 },
    );
    const goCore = path.join(root, "go-core");
    fs.mkdirSync(goCore, { mode: 0o700 });
    fs.symlinkSync(target, path.join(goCore, "profile.json"));
    expect(() => refuseProfileNewerThanBuild(root)).not.toThrow();
  });
});
