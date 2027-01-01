import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { isDeepStrictEqual } from "node:util";
import approved from "./native-toolchain.json" with { type: "json" };

const paths = ["developerDir", "clang", "ld", "sdkRoot"];
const builds = ["xcodeBuild", "sdkBuild"];
const hashes = ["clangSha256", "ldSha256"];
const fields = [...paths, ...builds, ...hashes].sort();

export function assertNativeToolchain(value) {
  if (
    !value ||
    typeof value !== "object" ||
    !isDeepStrictEqual(Object.keys(value).sort(), fields) ||
    !fields.every((key) => typeof value[key] === "string") ||
    !paths.every(
      (key) =>
        path.isAbsolute(value[key]) &&
        path.normalize(value[key]) === value[key] &&
        !/[\p{Cc}]/u.test(value[key]),
    ) ||
    !builds.every((key) => /^[0-9]+[A-Z][0-9]+[a-z]?$/u.test(value[key])) ||
    !hashes.every((key) => /^[a-f0-9]{64}$/u.test(value[key]))
  )
    throw new Error("NATIVE_TOOLCHAIN_INVALID");
  return value;
}

export function requireApprovedNativeToolchain(value) {
  if (!isDeepStrictEqual(assertNativeToolchain(value), approved))
    throw new Error("NATIVE_TOOLCHAIN_UNAPPROVED");
}

async function hashProgram(file) {
  if (!(await fs.stat(file)).isFile())
    throw new Error("NATIVE_TOOLCHAIN_INVALID");
  await fs.access(file, fs.constants.X_OK);
  const hash = createHash("sha256");
  for await (const chunk of createReadStream(file)) hash.update(chunk);
  return hash.digest("hex");
}

export async function measureNativeToolchain({ HOME, TMPDIR } = {}) {
  const env = { PATH: "/usr/bin:/bin", LC_ALL: "C", HOME, TMPDIR };
  const xcrun = (...args) =>
    execFileSync("/usr/bin/xcrun", ["--no-cache", ...args], {
      env,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "pipe"],
      timeout: 30000,
    }).trim();
  try {
    const xcode = xcrun("--find", "xcodebuild");
    const developerDir = path.resolve(xcode, "../../..");
    if (path.join(developerDir, "usr/bin/xcodebuild") !== xcode)
      throw new Error("NATIVE_TOOLCHAIN_INVALID");
    env.DEVELOPER_DIR = developerDir;
    const clang = xcrun("--sdk", "macosx", "--find", "clang");
    const ld = xcrun("--sdk", "macosx", "--find", "ld");
    const sdkRoot = xcrun("--sdk", "macosx", "--show-sdk-path");
    if (!(await fs.stat(sdkRoot)).isDirectory())
      throw new Error("NATIVE_TOOLCHAIN_INVALID");
    const xcodeBuild = xcrun("xcodebuild", "-version")
      .split("Build version ")
      .at(1);
    const sdkBuild = xcrun("--sdk", "macosx", "--show-sdk-build-version");
    const [clangSha256, ldSha256] = await Promise.all([
      hashProgram(clang),
      hashProgram(ld),
    ]);
    return Object.freeze(
      assertNativeToolchain({
        developerDir,
        clang,
        ld,
        sdkRoot,
        xcodeBuild,
        sdkBuild,
        clangSha256,
        ldSha256,
      }),
    );
  } catch (cause) {
    throw new Error("NATIVE_TOOLCHAIN_MISSING", { cause });
  }
}

export async function checkNativeToolchain(before, env) {
  const after = await measureNativeToolchain(env).catch(() => null);
  if (!isDeepStrictEqual(before, after))
    throw new Error("NATIVE_TOOLCHAIN_MOVED");
}
