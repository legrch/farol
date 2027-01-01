import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import {
  assertNativeToolchain,
  requireApprovedNativeToolchain,
} from "./native-toolchain.mjs";
import { updateArgument } from "./sparkle-package.mjs";
import path from "node:path";

// The packaged app's executable, apps/engine/cmd/launcher. The build compiles it
// with the engine and records it in build-manifest.json; package.mjs decides
// whether the package holds it or the shell script before it. See
// docs/reference/modules/release/signed-package.md.
export const LAUNCHER_ENTRY = "./apps/engine/cmd/launcher";
export const LAUNCHER_PATH = "Contents/MacOS/Farol";
// The macOS launcher links Cocoa. It loads Sparkle from the outer bundle at
// runtime. Leave room for the Objective-C bridge and the Go runtime.
const maximum = 32 * 1024 * 1024;

// Released copies up to 0.5.34 verify the next package with their own verifier,
// which knows exactly these bytes.
export const SCRIPT_LAUNCHER = `#!/bin/sh
set -eu

launcher_path=$0
case "$launcher_path" in
  /*) ;;
  *) launcher_path="$PWD/$launcher_path" ;;
esac
macos_dir=\${launcher_path%/*}
contents_dir=\${macos_dir%/*}
export ELECTRON_FORCE_IS_PACKAGED=true
exec "$contents_dir/Resources/app/farol-backend" run-desktop-launcher "$@"
`;

function fail() {
  throw new Error("NATIVE_LAUNCHER_INVALID");
}

export function assertLauncherDeclaration(value) {
  if (
    !value ||
    typeof value !== "object" ||
    Object.keys(value).sort().join("\0") !==
      "nativeToolchain\0path\0sha256\0size" ||
    value.path !== LAUNCHER_PATH ||
    !Number.isSafeInteger(value.size) ||
    value.size < 64 ||
    value.size > maximum ||
    !/^[a-f0-9]{64}$/u.test(value.sha256)
  )
    fail();
  assertNativeToolchain(value.nativeToolchain);
  return value;
}

/** Whether these bytes are the launcher that the build manifest declares. */
export function isDeclaredLauncher(bytes, declaration) {
  assertLauncherDeclaration(declaration);
  return (
    bytes.length === declaration.size &&
    createHash("sha256").update(bytes).digest("hex") === declaration.sha256 &&
    bytes.readUInt32LE(0) === 0xfeedfacf &&
    bytes.readUInt32LE(4) === 0x0100000c &&
    bytes.readUInt32LE(12) === 2
  );
}

const outputOf = (buildRoot) => path.join(buildRoot, "launcher/Farol");

/** Keeps the compiled launcher beside the build's app resources. */
export async function embedLauncher(buildRoot, built) {
  if (built?.entry !== LAUNCHER_ENTRY) fail();
  const declaration = assertLauncherDeclaration({
    path: LAUNCHER_PATH,
    size: built.size,
    sha256: built.sha256,
    nativeToolchain: built.nativeToolchain,
  });
  const output = outputOf(buildRoot);
  await fs.rm(path.dirname(output), { recursive: true, force: true });
  await fs.mkdir(path.dirname(output), { recursive: true });
  await fs.copyFile(built.path, output);
  await readLauncher(buildRoot, declaration);
  return declaration;
}

export async function readLauncher(buildRoot, declaration) {
  const file = outputOf(buildRoot);
  const stat = await fs.lstat(file);
  if (!stat.isFile() || stat.size > maximum) fail();
  const bytes = await fs.readFile(file);
  if (!isDeclaredLauncher(bytes, declaration)) fail();
  return bytes;
}

/**
 * The build manifest as a package carries it. The compiled launcher is a fact of
 * the build; a package names it only when it has it.
 */
export function packagedManifest(manifest, native, updates) {
  const { launcher, ...rest } = manifest;
  if (Object.hasOwn(rest, "updates") || Object.hasOwn(rest, "rawUpdates"))
    throw new Error("BUILD_UPDATES_UNEXPECTED");
  if (updates !== undefined) {
    if (!native) throw new Error("UPDATES_NATIVE_LAUNCHER_REQUIRED");
    requireApprovedNativeToolchain(launcher?.nativeToolchain);
    rest.updates = updates;
  }
  return native ? { ...rest, launcher } : rest;
}

/** The arguments of a build and a package, without the choice of the launcher. */
export function launcherChoice(arguments_) {
  const choices = arguments_.filter((value) => value.startsWith("--launcher="));
  if (
    choices.length > 1 ||
    choices.some((value) => value !== "--launcher=native")
  )
    throw new Error("LAUNCHER_ARGUMENT_INVALID");
  const updates = updateArgument(arguments_, choices.length === 1);
  return {
    native: choices.length === 1,
    ...(updates ? { updates } : {}),
    rest: arguments_.filter(
      (value) => !choices.includes(value) && !value.startsWith("--updates="),
    ),
  };
}
