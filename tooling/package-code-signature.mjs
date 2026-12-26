import { spawnSync } from "node:child_process";

// This verifies the Mach-O's own signature only. It does not sign the outer
// application, establish a Developer ID identity, or assert notarization.
export function verifyPackagedExecutableSignature(file) {
  const result = spawnSync(
    "/usr/bin/codesign",
    ["--verify", "--strict", file],
    {
      encoding: "utf8",
      timeout: 30_000,
      maxBuffer: 64 * 1024,
    },
  );
  if (result.error || result.signal || result.status !== 0)
    throw new Error("PACKAGE_EXECUTABLE_SIGNATURE_INVALID");
}

// The main executable of a bundle: codesign answers for the whole bundle, whose
// missing seal is not a fault of the executable.
export function verifyPackagedLauncherSignature(file) {
  const result = spawnSync(
    "/usr/bin/codesign",
    ["--verify", "--strict", "--ignore-resources", file],
    { encoding: "utf8", timeout: 30_000, maxBuffer: 64 * 1024 },
  );
  if (result.error || result.signal || result.status !== 0)
    throw new Error("PACKAGE_EXECUTABLE_SIGNATURE_INVALID");
}

/**
 * Whether nobody signed the app. `codesign -d --verbose=2` answers for the main
 * executable: a script has no signature, and a Go program has the ad hoc one of
 * its linker, which names no team and seals nothing.
 */
export function outerAppUnsigned({ status, stdout, stderr }, nativeLauncher) {
  const text = `${stdout}${stderr}`;
  if (!nativeLauncher)
    return status !== 0 && /code object is not signed at all/u.test(text);
  const lines = text.split("\n");
  return (
    status === 0 &&
    lines.some((line) =>
      /^CodeDirectory .*\bflags=0x20002\(adhoc,linker-signed\)/u.test(line),
    ) &&
    [
      "Signature=adhoc",
      "TeamIdentifier=not set",
      "Sealed Resources=none",
    ].every((line) => lines.includes(line)) &&
    !lines.some((line) => line.startsWith("Authority="))
  );
}
