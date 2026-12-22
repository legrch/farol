import { createHash } from "node:crypto";
import fs from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { createCoreArtifactVerifier } from "./artifact";

class Refusal extends Error {}
const verifier = createCoreArtifactVerifier({
  refuse(code) {
    throw new Refusal(code);
  },
  isRefusal: (error) => error instanceof Refusal,
});
const goos = process.platform as "darwin" | "linux";
const goarch = process.arch === "x64" ? "amd64" : "arm64";
// The smallest header the verifier accepts as this host's own executable.
function native(): Buffer {
  const bytes = Buffer.alloc(128);
  if (goos === "darwin") {
    bytes.writeUInt32LE(0xfeedfacf, 0);
    bytes.writeUInt32LE(goarch === "arm64" ? 0x0100000c : 0x01000007, 4);
    bytes.writeUInt32LE(2, 12);
  } else {
    Buffer.from([0x7f, 0x45, 0x4c, 0x46, 2, 1, 1]).copy(bytes);
    bytes.writeUInt16LE(2, 16);
    bytes.writeUInt16LE(goarch === "arm64" ? 183 : 62, 18);
    bytes.writeUInt32LE(1, 20);
  }
  return bytes;
}

let root: string;
let executable: string;
beforeEach(() => {
  root = fs.realpathSync(fs.mkdtempSync(path.join(tmpdir(), "farol-core-")));
  executable = path.join(root, "bin");
  fs.writeFileSync(executable, native(), { mode: 0o700 });
});
afterEach(() => fs.rmSync(root, { recursive: true, force: true }));

function inputs(bytes = native()) {
  const build = {
    buildId: "build",
    sourceSHA: "a".repeat(40),
    sourceTreeDigest: "b".repeat(64),
    platform: { goos, goarch } as const,
  };
  const binary = {
    path: "bin",
    size: bytes.length,
    sha256: createHash("sha256").update(bytes).digest("hex"),
  };
  return {
    artifact: { schema: "farol-core-artifact/1", build, binary },
    trusted: { artifactRoot: root, build, binary },
  };
}
const verify = (input = inputs()) =>
  verifier.verifyCoreExecutable(input.artifact, input.trusted);

describe("core executable attestation", () => {
  it("returns the exact attested path", () => {
    expect(verify()).toBe(executable);
  });

  it("refuses a declaration that differs from the trusted one", () => {
    const input = inputs();
    expect(() =>
      verify({
        ...input,
        artifact: {
          ...input.artifact,
          build: { ...input.artifact.build, buildId: "other" },
        },
      }),
    ).toThrow("core_artifact_binding_mismatch");
  });

  it("refuses accessors, extra fields and escaping paths", () => {
    const { artifact } = inputs();
    for (const value of [
      { ...artifact, extra: 1 },
      { ...artifact, binary: { ...artifact.binary, path: "a/../bin" } },
      Object.defineProperty({ ...artifact }, "schema", {
        get: () => artifact.schema,
        enumerable: true,
      }),
    ])
      expect(() => verifier.parseCoreArtifactDeclaration(value)).toThrow(
        "invalid_core_artifact",
      );
  });

  it("refuses changed bytes of the same size", () => {
    const input = inputs();
    const changed = native();
    changed[100] = 1;
    fs.writeFileSync(executable, changed);
    expect(() => verify(input)).toThrow("core_artifact_digest_mismatch");
  });

  it("refuses a script even when its digest is the trusted one", () => {
    const script = Buffer.from("#!/bin/sh\n".padEnd(128));
    fs.writeFileSync(executable, script);
    expect(() => verify(inputs(script))).toThrow(
      "core_artifact_not_native_executable",
    );
  });

  it("refuses a hard link and a symlink", () => {
    fs.linkSync(executable, path.join(root, "second"));
    expect(() => verify()).toThrow("core_artifact_not_owned_file");
    fs.rmSync(executable);
    fs.symlinkSync(path.join(root, "second"), executable);
    expect(() => verify()).toThrow("core_artifact_not_owned_file");
  });

  it("classifies a missing file as unreadable", () => {
    fs.rmSync(executable);
    expect(() => verify()).toThrow("core_artifact_unreadable");
  });
});
