import { createHash } from "node:crypto";
import fs from "node:fs/promises";

// PINNED ARTIFACT. The bytes of resources/native/safe_open.py (shipped as
// computer-safe-open.py) are reviewed as they are: every change, even to a
// comment, needs a new pin here.
// tests/integration/native-helper-contract.test.mjs fails when the file drifts.
export const NATIVE_SAFE_OPEN_HELPER = Object.freeze({
  source: "resources/native/safe_open.py",
  output: "computer-safe-open.py",
  sha256: "b4b5adc34fea7ee7caa9f5e0400a5f862e61a5d2db8f7b86f381fd1f850e580a",
  size: 133092,
  mode: 0o644,
});

export function assertNativeHelperBytes(bytes) {
  if (
    !Buffer.isBuffer(bytes) ||
    bytes.length !== NATIVE_SAFE_OPEN_HELPER.size ||
    createHash("sha256").update(bytes).digest("hex") !==
      NATIVE_SAFE_OPEN_HELPER.sha256
  ) {
    throw new Error("NATIVE_HELPER_IDENTITY_INVALID");
  }
}

export async function verifyNativeHelper(file) {
  const stat = await fs.lstat(file);
  if (
    !stat.isFile() ||
    stat.isSymbolicLink() ||
    (stat.mode & 0o777) !== NATIVE_SAFE_OPEN_HELPER.mode
  ) {
    throw new Error("NATIVE_HELPER_MODE_INVALID");
  }
  assertNativeHelperBytes(await fs.readFile(file));
}

// Verifier side. A package is judged by the digest that its own build manifest
// records for `computer-safe-open.py` (entrySha256, already checked against
// every entry's bytes), with the regular-file and mode checks. The producer side
// (tooling/build.mjs, verifyNativeHelper) pins what this source ships.
export async function verifyPackagedNativeHelper(file, manifestSha256) {
  if (!/^[a-f0-9]{64}$/u.test(manifestSha256 ?? "")) {
    throw new Error("NATIVE_HELPER_MANIFEST_DIGEST_INVALID");
  }
  const stat = await fs.lstat(file);
  if (
    !stat.isFile() ||
    stat.isSymbolicLink() ||
    (stat.mode & 0o777) !== NATIVE_SAFE_OPEN_HELPER.mode
  ) {
    throw new Error("NATIVE_HELPER_MODE_INVALID");
  }
  const actual = createHash("sha256")
    .update(await fs.readFile(file))
    .digest("hex");
  if (actual !== manifestSha256) {
    throw new Error("NATIVE_HELPER_IDENTITY_INVALID");
  }
}
