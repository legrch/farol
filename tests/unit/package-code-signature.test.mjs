import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import {
  outerAppUnsigned,
  verifyPackagedExecutableSignature,
} from "../../tooling/package-code-signature.mjs";

const roots = [];
afterEach(async () => {
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

describe.skipIf(process.platform !== "darwin")(
  "native executable signature",
  () => {
    it("accepts an intact system signature and refuses changed executable bytes", async () => {
      const root = await fs.mkdtemp(
        path.join(os.tmpdir(), "farol-codesign-test-"),
      );
      roots.push(root);
      const executable = path.join(root, "executable");
      await fs.copyFile("/usr/bin/true", executable);
      expect(() => verifyPackagedExecutableSignature(executable)).not.toThrow();
      const bytes = await fs.readFile(executable);
      bytes[4096] ^= 1;
      await fs.writeFile(executable, bytes);
      expect(() => verifyPackagedExecutableSignature(executable)).toThrow(
        "PACKAGE_EXECUTABLE_SIGNATURE_INVALID",
      );
    });
  },
);

// What `codesign -d --verbose=2` said of an app whose executable is a Go
// program that only its linker signed.
const linker = `Executable=/x/Farol.app/Contents/MacOS/Farol
Identifier=a.out
Format=app bundle with Mach-O thin (arm64)
CodeDirectory v=20400 size=12345 flags=0x20002(adhoc,linker-signed) hashes=383+0 location=embedded
Signature=adhoc
Info.plist=not bound
TeamIdentifier=not set
Sealed Resources=none
`;
const said = (stderr, status = 0) => ({ status, stdout: "", stderr });

describe("an app that nobody signed", () => {
  const none = said("Farol.app: code object is not signed at all\n", 1);
  it("has no signature with the script, and only the linker's with the program", () => {
    expect(outerAppUnsigned(none, false)).toBe(true);
    expect(outerAppUnsigned(said(linker), true)).toBe(true);
  });
  it.each([
    ["a program's signature under the script", said(linker), false],
    ["no signature under the program", none, true],
    ["no answer", { status: null, stdout: null, stderr: null }, true],
    [
      "an ad hoc signature of the whole app",
      said(
        linker
          .replace("0x20002(adhoc,linker-signed)", "0x2(adhoc)")
          .replace("Resources=none", "Resources version=2 rules=13 files=9"),
      ),
      true,
    ],
    [
      "a team",
      said(
        linker.replace("TeamIdentifier=not set", "TeamIdentifier=ABCDE12345"),
      ),
      true,
    ],
    ["an authority", said(`${linker}Authority=Somebody\n`), true],
  ])("is not one with %s", (_name, answer, native) => {
    expect(outerAppUnsigned(answer, native)).toBe(false);
  });
});
