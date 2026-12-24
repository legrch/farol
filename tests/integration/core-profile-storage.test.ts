import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import {
  openNativeProfileStorage,
  openExistingNativeProfileStorage,
  refuseProfileNewerThanBuild,
} from "../../apps/desktop/bridge/storage.ts";

// Real disposable private filesystem only. These tests launch no Go backend,
// browser or provider and do not establish journal retirement/reopen permission.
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
describe("native profile storage selection", () => {
  it("adds only Go storage to a retained pre-Go desktop directory", () => {
    const root = fixture();
    // Invented bytes only; no real configuration, credential or transcript.
    const retained = new Map([
      ["configuration.json", "synthetic configuration and read-only grants\n"],
      ["connector-reference.json", "synthetic credential reference\n"],
      ["last-quit.json", "synthetic unconfirmed quit\n"],
      ["installed-updates/retained.json", "synthetic unknown operation\n"],
    ]);
    fs.mkdirSync(path.join(root, "installed-updates"), { mode: 0o700 });
    for (const [name, bytes] of retained)
      fs.writeFileSync(path.join(root, name), bytes, { mode: 0o600 });
    const before = new Map(
      [...retained.keys()].map((name) => [
        name,
        fs.lstatSync(path.join(root, name), { bigint: true }),
      ]),
    );
    const selected = openNativeProfileStorage(root, "computer");
    expect(selected.storeMode).toBe("create");
    for (const [name, bytes] of retained) {
      const after = fs.lstatSync(path.join(root, name), { bigint: true });
      const original = before.get(name)!;
      for (const field of [
        "dev",
        "ino",
        "mode",
        "nlink",
        "size",
        "mtimeNs",
        "ctimeNs",
      ] as const)
        expect(after[field]).toBe(original[field]);
      expect(fs.readFileSync(path.join(root, name), "utf8")).toBe(bytes);
    }
    expect(fs.readdirSync(path.join(root, "installed-updates"))).toEqual([
      "retained.json",
    ]);
    for (const child of ["chat", "task", "computer/mutations"])
      expect(fs.readdirSync(path.join(selected.root, child))).toEqual([]);
    expect(fs.readdirSync(path.join(selected.root, "computer"))).toEqual([
      "mutations",
    ]);
    const marker = JSON.parse(
      fs.readFileSync(path.join(selected.root, "profile.json"), "utf8"),
    );
    expect(marker).toEqual({
      schema: "farol-native-profile/2",
      profileId: selected.profileId,
      computerId: "computer",
    });
    // Selection alone has not opened Go or made any retained desktop record
    // safe to consume. It must not copy grants or settle those records.
  });
  it("creates once and reuses the same identity without recreating journals", () => {
    const root = fixture();
    const first = openNativeProfileStorage(root, "computer");
    expect(first.storeMode).toBe("create");
    fs.writeFileSync(path.join(first.root, "computer", "sentinel"), "retained");
    const next = openNativeProfileStorage(root, "computer");
    expect(next).toEqual({ ...first, storeMode: "open" });
    expect(
      fs.readFileSync(path.join(first.root, "computer", "sentinel"), "utf8"),
    ).toBe("retained");
  });
  it("never adopts another computer's retained profile", () => {
    const root = fixture();
    const first = openNativeProfileStorage(root, "original");
    expect(() => openNativeProfileStorage(root, "other")).toThrow(
      "native_profile_storage_invalid",
    );
    expect(openNativeProfileStorage(root, "original").profileId).toBe(
      first.profileId,
    );
  });
  it("completes a first provisioning that was cut short", () => {
    const root = fixture();
    fs.mkdirSync(path.join(root, "go-core"), { mode: 0o700 });
    const selected = openNativeProfileStorage(root, "computer");
    expect(selected.storeMode).toBe("create");
    for (const child of ["chat", "task", "computer/mutations"])
      expect(fs.readdirSync(path.join(selected.root, child))).toEqual([]);
    expect(fs.readdirSync(selected.root).sort()).toEqual([
      "chat",
      "computer",
      "profile.json",
      "task",
    ]);
    const marker = fs.lstatSync(path.join(selected.root, "profile.json"));
    expect([marker.nlink, marker.mode & 0o777]).toEqual([1, 0o600]);
    // Until a core has published its store, the same profile asks to create.
    expect(openNativeProfileStorage(root, "computer")).toEqual(selected);
  });
  it("never provisions over a served profile that lost its store", () => {
    const root = fixture();
    const goCore = path.join(root, "go-core");
    fs.mkdirSync(path.join(goCore, "chat"), { recursive: true, mode: 0o700 });
    fs.writeFileSync(path.join(goCore, "chat", "fresh-session.claim"), "", {
      mode: 0o600,
    });
    const before = fs.readdirSync(goCore, { recursive: true }).sort();
    expect(() => openNativeProfileStorage(root, "computer")).toThrow();
    expect(fs.readdirSync(goCore, { recursive: true }).sort()).toEqual(before);
  });
  it("refuses redirected root and leaves the target untouched", () => {
    const root = fixture();
    const other = fixture();
    fs.symlinkSync(other, path.join(root, "go-core"));
    expect(() => openNativeProfileStorage(root, "computer")).toThrow(
      "native_profile_storage_invalid",
    );
    expect(fs.readdirSync(other)).toEqual([]);
  });
  it("refuses a non-private parent before creating anything", () => {
    const root = fixture();
    fs.chmodSync(root, 0o755);
    expect(() => openNativeProfileStorage(root, "computer")).toThrow(
      "native_profile_storage_invalid",
    );
    expect(fs.readdirSync(root)).toEqual([]);
  });
  it.each(["symlink", "hardlink", "oversized", "unknown-field"])(
    "refuses %s marker without changing retained state",
    (kind) => {
      const root = fixture();
      const first = openNativeProfileStorage(root, "computer");
      const marker = path.join(first.root, "profile.json");
      if (kind === "oversized") fs.writeFileSync(marker, " ".repeat(4097));
      else if (kind === "unknown-field") {
        const value = JSON.parse(fs.readFileSync(marker, "utf8"));
        fs.writeFileSync(marker, JSON.stringify({ ...value, approval: true }));
      } else {
        const other = path.join(first.root, "original.json");
        fs.renameSync(marker, other);
        if (kind === "symlink") fs.symlinkSync(other, marker);
        else fs.linkSync(other, marker);
      }
      expect(() => openNativeProfileStorage(root, "computer")).toThrow();
      expect(fs.existsSync(first.root)).toBe(true);
    },
  );
});

describe("existing recovery profile selection", () => {
  it("retains version-2 identity and files without requiring the old mutation journal", () => {
    const root = fixture();
    const first = openNativeProfileStorage(root, "computer");
    const marker = path.join(first.root, "profile.json");
    const before = fs.lstatSync(marker, { bigint: true });
    const bytes = fs.readFileSync(marker);
    // Lost or independently owned journal state must not be opened or repaired
    // merely to select Computer owner reads. Go still qualifies base roots.
    fs.rmdirSync(path.join(first.root, "computer", "mutations"));
    const selected = openExistingNativeProfileStorage(root, "computer");
    expect(selected).toEqual({
      ...first,
      storeMode: "open",
      settingsMutations: false,
    });
    const after = fs.lstatSync(marker, { bigint: true });
    for (const field of [
      "dev",
      "ino",
      "mode",
      "nlink",
      "size",
      "mtimeNs",
      "ctimeNs",
    ] as const)
      expect(after[field]).toBe(before[field]);
    expect(fs.readFileSync(marker)).toEqual(bytes);
    expect(fs.existsSync(path.join(first.root, "computer", "mutations"))).toBe(
      false,
    );
  });
  it("does not create missing Go storage in an existing private state directory", () => {
    const root = fixture();
    expect(() => openExistingNativeProfileStorage(root, "computer")).toThrow();
    expect(fs.readdirSync(root)).toEqual([]);
  });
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
        path.resolve("apps/desktop/bridge/storage.ts"),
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
    expect(() => openNativeProfileStorage(root, "computer")).toThrow(
      "native_profile_storage_invalid",
    );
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
