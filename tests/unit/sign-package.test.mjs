import nativeToolchain from "../../tooling/native-toolchain.json" with { type: "json" };
import {
  source as sparkleSource,
  frameworkInventory,
  frameworkPath,
  updatePlist,
  notice,
} from "../../tooling/sparkle-package.mjs";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync, readdirSync, writeFileSync } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { treeDigest } from "../../tooling/artifact-digest.mjs";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import { toolRunner } from "../../tooling/apple-tools.mjs";
import { holdFileLock } from "../../tooling/file-lock.mjs";
import {
  SCRIPT_LAUNCHER,
  packagedManifest,
} from "../../tooling/native-launcher.mjs";
import {
  ELECTRON_RUNTIME,
  runtimeClosure,
} from "../../tooling/runtime-contract.mjs";
import {
  rewriteHostDeclarations,
  signPackage,
} from "../../tooling/sign-package.mjs";
import {
  INNER_COMPONENTS,
  LAUNCHER,
  RESOURCES,
  LAST_UNSIGNED_RELEASE,
  RUNTIME,
  SIGNING_TEAM_ID,
  assertAboveLastUnsigned,
} from "../../tooling/signing-policy.mjs";
import { SUBMISSION, scriptedSigner } from "../support/scripted-signer.mjs";
import {
  program,
  putFile,
  sealPackage,
  writePrograms,
} from "../support/unsigned-package.mjs";

import { verifySignedPackage } from "../../tooling/signed-package.mjs";
import { verifyPackageContent } from "../../tooling/verify-package-content.mjs";
import { TUNNEL_CLIENT } from "../../apps/desktop/computer/connector/command/client.ts";
import { attestShellRuntime } from "../../apps/desktop/resources/runtime.ts";

const feed = {
  feedUrl: "https://example.test/updates.xml",
  publicEdKey: Buffer.alloc(32, 1).toString("base64"),
};
const TEAM = "TESTTEAM01";
const IDENTITY = `Developer ID Application: Nobody (${TEAM})`;
const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");
const json = (value) => `${JSON.stringify(value, null, 2)}\n`;
const readJSON = async (file) => JSON.parse(await fs.readFile(file, "utf8"));

let root;
let source;
let app;
let work;
let output;
let vendor;
let treeSha256;
let candidate;
let checkout;
// The signing fixture is one above whatever the last unsigned release is.
const [major, minor, patch] = LAST_UNSIGNED_RELEASE.version.split(".");
const VERSION = `${major}.${minor}.${Number(patch) + 1}`;
const BUILD = String(Number(LAST_UNSIGNED_RELEASE.buildVersion) + 1);
beforeEach(async () => {
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-sign-package-")),
  );
  source = path.join(root, "package");
  app = path.join(source, "Farol.app");
  work = path.join(root, "signing");
  output = path.join(root, "signed");
  await writePackage();
});
afterEach(() => fs.rm(root, { recursive: true, force: true }));

const put = (name, bytes, mode) => putFile(app, name, bytes, mode);

async function writePackage() {
  treeSha256 = await writePrograms(app, feed);
  await seal();
}

/** Writes the manifests and digests that a build gives these bytes. */
async function seal(change = {}) {
  ({ vendor, candidate, checkout } = await sealPackage({
    source,
    feed,
    treeSha256,
    version: VERSION,
    buildVersion: BUILD,
    vendor,
    change,
  }));
}
afterEach(() => {
  vendor = undefined;
});

// The record lies beside the folder that has a scratch folder for each run.
const recordFile = () => `${work}.notary.json`;
const scratch = () => path.join(work, readdirSync(work)[0]);
const startOver = async () => {
  await fs.rm(work, { recursive: true, force: true });
  await fs.rm(recordFile(), { force: true });
};
const stage = (signer, options = {}) =>
  signPackage({
    source,
    work,
    output,
    identity: IDENTITY,
    notaryProfile: "farol-notary",
    treeSha256,
    team: TEAM,
    updates: feed,
    vendor,
    candidate,
    checkout: async () => checkout,
    run: signer.run,
    ...options,
  });
async function refused(signer, code, options) {
  await expect(stage(signer, options)).rejects.toThrow(code);
  await expect(fs.lstat(output)).rejects.toMatchObject({ code: "ENOENT" });
}

// Substitute the reviewed input pins for this small scripted build only.
vi.mock("../../tooling/runtime-contract.mjs", async (importOriginal) => {
  const actual = await importOriginal();
  return { ...actual, ELECTRON_RUNTIME: { ...actual.ELECTRON_RUNTIME } };
});
vi.mock(
  "../../apps/desktop/computer/connector/command/client.ts",
  async (importOriginal) => {
    const actual = await importOriginal();
    return { ...actual, TUNNEL_CLIENT: { ...actual.TUNNEL_CLIENT } };
  },
);

// A lock that says it was lost: its holder cannot be ended from here.
const lockFault = vi.hoisted(() => ({ lost: false }));
vi.mock("../../tooling/file-lock.mjs", async (importOriginal) => {
  const actual = await importOriginal();
  const holdFileLock = async (...all) => {
    const lock = await actual.holdFileLock(...all);
    if (lock.state !== "locked") return lock;
    return { ...lock, lost: async () => lockFault.lost || lock.lost() };
  };
  return { ...actual, holdFileLock };
});
afterEach(() => {
  lockFault.lost = false;
});

describe("reading a whole signed app with scripted Apple tools", () => {
  const runtimePin = ELECTRON_RUNTIME.extractedTreeDigest;
  const tunnelPin = { ...TUNNEL_CLIENT };
  afterEach(() => {
    ELECTRON_RUNTIME.extractedTreeDigest = runtimePin;
    Object.assign(TUNNEL_CLIENT, tunnelPin);
  });
  async function signedFixture() {
    const signer = scriptedSigner();
    const artifact = await stage(signer);
    const appPath = path.join(output, "Farol.app");
    ELECTRON_RUNTIME.extractedTreeDigest = vendor.runtimeTree;
    TUNNEL_CLIENT.size = program("tunnel-client").length;
    TUNNEL_CLIENT.sha256 = vendor["tunnel-client"];
    const build = await readJSON(
      path.join(app, RESOURCES, "build-identity.json"),
    );
    return {
      artifact: {
        ...build,
        ...artifact,
        treeDigestVersion: "farol.tree-digest/v2",
      },
      appPath,
      treeSha256,
      team: TEAM,
      run: signer.run,
      expectedVersion: VERSION,
      expectedBuildVersion: BUILD,
      expectedChannel: "github-stable",
    };
  }
  it("recovers the exact manifest bytes in package order", async () => {
    const original = await fs.readFile(
      path.join(app, RESOURCES, "build-manifest.json"),
    );
    expect(Object.keys(JSON.parse(original)).at(-1)).toBe("launcher");
    const input = await signedFixture();
    const declaration = await readJSON(
      path.join(output, "signed-derivative.json"),
    );
    expect(declaration.raw.buildManifestSha256).toBe(sha256(original));
    await expect(verifySignedPackage(input)).resolves.toBeTruthy();
  });
  it("refuses a replacement raw manifest even when the artifact names the new tree", async () => {
    const input = await signedFixture();
    await fs.appendFile(path.join(app, RESOURCES, "build-manifest.json"), " ");
    input.artifact.rawArtifactSha256 = await treeDigest(app);
    await expect(
      verifySignedPackage({ ...input, rawAppPath: app }),
    ).rejects.toThrow("SIGNED_DERIVATIVE_RAW_MISMATCH");
  });
  it("binds the whole stapled app to its declaration and the pinned team", async () => {
    const input = await signedFixture();
    const digest = await treeDigest(path.join(input.appPath, RUNTIME));
    await expect(verifySignedPackage(input)).resolves.toBe(digest);
    await expect(
      verifySignedPackage({ ...input, rawAppPath: app }),
    ).resolves.toBe(digest);
    await expect(
      verifySignedPackage({
        ...input,
        run: scriptedSigner({
          unanswered: (tool) => (tool === "codesign" ? "timeout" : undefined),
        }).run,
      }),
    ).rejects.toThrow("TOOL_UNANSWERED");
    await expect(verifyPackageContent({ ...input, team: "" })).rejects.toThrow(
      "SIGNING_TEAM_UNPINNED",
    );
    await expect(
      verifyPackageContent({ ...input, team: "OTHERTEAM1" }),
    ).rejects.toThrow("PACKAGE_SIGNING_IDENTITY_INVALID");
    for (const patch of [
      { notarized: false },
      { schema: 7 },
      { signing: { ...input.artifact.signing, reason: "unsigned" } },
    ])
      await expect(
        verifyPackageContent({
          ...input,
          artifact: { ...input.artifact, ...patch },
        }),
      ).rejects.toThrow("PACKAGE_SIGNING_IDENTITY_INVALID");
    await expect(
      verifySignedPackage({
        ...input,
        run: scriptedSigner({ unanswered: () => "timeout" }).run,
      }),
    ).rejects.toThrow("TOOL_UNANSWERED");
    await fs.writeFile(path.join(input.appPath, "Contents", "extra"), "extra");
    input.artifact.artifactSha256 = await treeDigest(input.appPath);
    await expect(verifyPackageContent(input)).rejects.toThrow(
      "PACKAGE_CONTENTS_SET_INVALID",
    );
  });
  it("refuses a signature from a different team even when the artifact names the pinned team", async () => {
    const input = await signedFixture();
    function run(tool, args) {
      const result = input.run(tool, args);
      if (
        tool === "codesign" &&
        args[0] === "-d" &&
        args.includes("--verbose=4")
      )
        return { ...result, stderr: result.stderr.replace(TEAM, "OTHERTEAM1") };
      return result;
    }
    await expect(verifySignedPackage({ ...input, run })).rejects.toThrow(
      "SIGNATURE_TEAM_REFUSED",
    );
  });
  const helper = INNER_COMPONENTS.find((part) => part.path.includes("Helper"));
  it.each([
    RESOURCES + "/farol-backend",
    RESOURCES + "/tunnel-client",
    helper.executable,
    frameworkPath + "/Versions/B/Sparkle",
    LAUNCHER,
  ])(
    "refuses a changed byte of %s even with a new tree digest",
    async (name) => {
      const input = await signedFixture();
      const target = path.join(input.appPath, name);
      const bytes = await fs.readFile(target);
      bytes[40] ^= 1;
      const mode = (await fs.stat(target)).mode;
      await fs.chmod(target, 0o700);
      await fs.writeFile(target, bytes);
      await fs.chmod(target, mode & 0o777);
      input.artifact.artifactSha256 = await treeDigest(input.appPath);
      await expect(verifySignedPackage(input)).rejects.toThrow();
    },
  );
  it("requires the stapled ticket and a matching private declaration", async () => {
    const input = await signedFixture();
    const file = path.join(output, "signed-derivative.json");
    await expect(
      verifySignedPackage({
        ...input,
        artifact: {
          ...input.artifact,
          signing: {
            ...input.artifact.signing,
            derivativeSha256: "f".repeat(64),
          },
        },
      }),
    ).rejects.toThrow("SIGNED_DERIVATIVE_DIGEST_MISMATCH");
    await fs.rename(file, file + ".aside");
    await expect(verifySignedPackage(input)).rejects.toThrow("ENOENT");
    await fs.rename(file + ".aside", file);
    await fs.rm(path.join(input.appPath, "Contents/CodeResources"));
    input.artifact.artifactSha256 = await treeDigest(input.appPath);
    await expect(verifySignedPackage(input)).rejects.toThrow(
      "STAPLE_TICKET_MISSING",
    );
  });
  it.each([
    ["raw", RESOURCES + "/farol-backend"],
    ["raw", RESOURCES + "/tunnel-client"],
    ["raw", LAUNCHER],
    ["raw", RUNTIME],
    ["raw", frameworkPath + "/Versions/B/Autoupdate"],
    ["raw", frameworkPath + "/Versions/B/Updater.app"],
    ["raw", frameworkPath],
    ["signed", helper.path],
    ["raw", helper.path],
  ])(
    "refuses a rehashed declaration of other %s bytes for %s",
    async (side, target) => {
      const input = await signedFixture();
      const file = path.join(output, "signed-derivative.json");
      const declaration = await readJSON(file);
      declaration[side].components.find((part) => part.path === target)[
        side
      ].sha256 = "f".repeat(64);
      const text = json(declaration);
      await fs.writeFile(file, text);
      input.artifact.signing.derivativeSha256 = sha256(text);
      // The private build adds independent measurements of nested helpers.
      const rawAppPath =
        side === "raw" && target === helper.path ? app : undefined;
      await expect(
        verifySignedPackage({ ...input, rawAppPath }),
      ).rejects.toThrow();
    },
  );
});

describe("the signing stage", () => {
  it("refuses a changed framework with a matching receipt before signing", async () => {
    await put(frameworkPath + "/Versions/B/Sparkle", program("changed"), 0o755);
    await seal();
    const signer = scriptedSigner();
    await refused(signer, "SPARKLE_FRAMEWORK_UNTRUSTED");
    expect(signer.calls).toEqual([]);
  });
  it("signs inside out, notarizes once, staples, and every hash is true", async () => {
    const before = await treeDigest(source);
    const signer = scriptedSigner();
    const artifact = await stage(signer);

    const copy = signer.signed().at(-1);
    expect(path.relative(work, copy)).toMatch(
      /^run-\d+-[0-9a-f-]+\/Farol\.app$/u,
    );
    expect(signer.signed()).toEqual([
      ...INNER_COMPONENTS.map(({ path: name }) => path.join(copy, name)),
      copy,
    ]);
    const outside = signer.calls
      .filter(([tool]) => tool !== "codesign")
      .map(([tool, first]) => `${tool} ${first}`);
    expect(outside).toEqual([
      "ditto -c",
      "notarytool submit",
      "notarytool wait",
      "notarytool info",
      "stapler staple",
      "stapler validate",
    ]);
    expect(signer.calls.at(-1)[0]).toBe("codesign");

    const signed = path.join(output, "Farol.app");
    expect((await fs.readdir(output)).sort()).toEqual([
      "Farol.app",
      "artifact.json",
      "signed-derivative.json",
    ]);
    expect(await readJSON(path.join(output, "artifact.json"))).toEqual(
      artifact,
    );
    const derivative = await fs.readFile(
      path.join(output, "signed-derivative.json"),
    );
    expect(artifact).toMatchObject({
      schema: 8,
      artifactPath: signed,
      artifactSha256: await treeDigest(signed),
      notarized: true,
      signing: {
        kind: "developer-id",
        teamId: TEAM,
        identifier: "io.github.legrch.farol",
        runtimeBytes: "signed-vendor-derivative",
        derivativeSha256: sha256(derivative),
        notarySubmissionId: SUBMISSION,
      },
    });
    await fs.access(path.join(signed, "Contents/CodeResources"));

    const resources = path.join(signed, RESOURCES);
    const manifest = await readJSON(
      path.join(resources, "build-manifest.json"),
    );
    for (const [name, digest] of Object.entries(manifest.entrySha256))
      expect(sha256(await fs.readFile(path.join(resources, name)))).toBe(
        digest,
      );
    expect(await readJSON(path.join(resources, "core-artifact.json"))).toEqual(
      manifest.core,
    );
    const host = await fs.readFile(path.join(resources, "main.cjs"), "utf8");
    for (const name of [
      "farol-backend",
      "tunnel-client",
      "core-artifact.json",
    ]) {
      const bytes = await fs.readFile(path.join(resources, name));
      const raw = await fs.readFile(path.join(app, RESOURCES, name));
      expect(bytes.equals(raw)).toBe(false);
      expect(host).toContain(
        `path: "${name}", size: ${bytes.length}, sha256: "${sha256(bytes)}"`,
      );
      expect(host).not.toContain(sha256(raw));
    }
    // The host measures the runtime before it starts the engine, and refuses
    // one that is not the tree compiled into it.
    const [, compiled] = /treeSHA256: "([a-f0-9]{64})"/u.exec(host);
    expect(compiled).not.toBe(vendor.runtimeTree);
    expect(compiled).toBe(await treeDigest(path.join(signed, RUNTIME)));
    const { declaration: support } = await readJSON(
      new URL("../fixtures/shell-launch.json", import.meta.url),
    );
    support.runtime.treeSHA256 = compiled;
    await expect(
      attestShellRuntime(
        await fs.realpath(signed),
        support,
        performance.now() + 10_000,
      ),
    ).resolves.toMatchObject({ path: await fs.realpath(signed) });
    // The launcher's signature covers this manifest, so it keeps the raw digest.
    expect(manifest.launcher).toBeUndefined();
    expect(manifest.rawLauncher.sha256).toBe(sha256(program(LAUNCHER)));
    // What came from the vendor is called raw, and the rest is called signed.
    expect(artifact).toMatchObject({
      rawArtifactSha256: candidate.artifactSha256,
      rawElectronTreeSha256: vendor.runtimeTree,
      runtime: {
        layout: "nested-signed-vendor-derivative",
        rawDistribution: ELECTRON_RUNTIME.distribution,
      },
    });
    expect(artifact).not.toHaveProperty("electronSourceSha256");
    expect(artifact.runtime).not.toHaveProperty("distribution");

    const declaration = JSON.parse(derivative);
    const rights = Object.fromEntries(
      declaration.signed.components.map((component) => [
        path.basename(component.path),
        Object.keys(component.signature.entitlements.values),
      ]),
    );
    const jit = "com.apple.security.cs.allow-jit";
    expect(rights).toMatchObject({
      Farol: [],
      "farol-backend": [],
      "tunnel-client": [],
      Autoupdate: [],
      "Updater.app": [],
      "Sparkle.framework": [],
      "Electron Helper.app": [jit],
      "Electron Helper (GPU).app": [jit],
      "Electron Helper (Renderer).app": [jit],
      "Electron Helper (Plugin).app": [],
      "Electron Runtime.app": [jit, "com.apple.security.device.audio-input"],
    });
    expect(
      declaration.signed.components.every(
        ({ signature }) => signature.hardenedRuntime,
      ),
    ).toBe(true);
    // The unsigned package stays as it was, and nothing unfinished stays.
    expect(await treeDigest(source)).toBe(before);
    for (const gone of [work, recordFile()])
      await expect(fs.lstat(gone)).rejects.toMatchObject({ code: "ENOENT" });
  });

  // The installer carries the same team, so it cannot trust one that nobody
  // signs with, nor miss the one that somebody does.
  it("does nothing without the pinned team and its Developer ID", async () => {
    expect(SIGNING_TEAM_ID).toBe("86WTRL7VG2");
    for (const [code, options] of [
      ["SIGNING_TEAM_UNPINNED", { team: "" }],
      ["SIGNING_TEAM_UNPINNED", { team: "testteam01" }],
      // Without an override the pin applies, and it is not the fixture's team.
      ["SIGNING_IDENTITY_REFUSED", { team: undefined }],
      ["SIGNING_IDENTITY_REFUSED", { identity: undefined }],
      ["SIGNING_IDENTITY_REFUSED", { identity: "-" }],
      [
        "SIGNING_IDENTITY_REFUSED",
        { identity: "Developer ID Application: Other (OTHERTEAM1)" },
      ],
      [
        "SIGNING_IDENTITY_REFUSED",
        { identity: `Apple Development: Nobody (${TEAM})` },
      ],
      ["NOTARY_PROFILE_INVALID", { notaryProfile: "--password" }],
    ]) {
      const signer = scriptedSigner();
      await refused(signer, code, options);
      expect(signer.calls).toEqual([]);
    }
  });

  it("refuses as a command an identity of another team", () => {
    const result = spawnSync(
      process.execPath,
      [
        "tooling/sign-package.mjs",
        `--identity=${IDENTITY}`,
        "--notary-profile=farol-notary",
      ],
      { encoding: "utf8" },
    );
    expect(result.status).toBe(1);
    expect(result.stderr).toBe("SIGNING_IDENTITY_REFUSED\n");
  });

  it.each([
    ["SIGNATURE_TEAM_REFUSED", { team: "OTHERTEAM1" }],
    ["SIGNATURE_IDENTIFIER_REFUSED", { identifier: "com.example.other" }],
    ["SIGNATURE_AD_HOC", { adhoc: true, team: "not set" }],
    ["SIGNATURE_MISSING", null],
    ["SIGNATURE_RUNTIME_MISSING", { flags: "none" }],
    ["SIGNATURE_TIMESTAMP_MISSING", { timestamp: false }],
    ["SIGNATURE_INVALID", { requirement: 'identifier "x"' }],
    [
      "SIGNATURE_ENTITLEMENTS_REFUSED",
      {
        entitlements:
          '<plist version="1.0"><dict><key>com.apple.security.cs.disable-library-validation</key><true/></dict></plist>',
      },
    ],
  ])("refuses %s, inside and outside", async (code, facts) => {
    for (const name of ["farol-backend", "Farol.app"]) {
      const signer = scriptedSigner({
        sign: (target) => (target.endsWith(`/${name}`) ? facts : undefined),
      });
      await refused(signer, code);
      expect(signer.count("notarytool", "submit")).toBe(0);
    }
  });

  it.each([
    ["the seal", "codesign", "Farol.app", 0],
    ["the submission", "notarytool", "submit", 1],
    ["the notary's answer", "notarytool", "info", 1],
  ])(
    "refuses a file that changed after %s",
    async (_name, tool, what, sent) => {
      for (const name of ["shell.html", "farol-backend"]) {
        await startOver();
        let done = false;
        const signer = scriptedSigner({
          after: (called, arguments_) => {
            const signedNow =
              called === "codesign"
                ? arguments_[0] === "--force" &&
                  arguments_.at(-1).endsWith(`/${what}`)
                : arguments_[0] === what;
            if (done || called !== tool || !signedNow) return;
            done = true;
            const file = path.join(scratch(), "Farol.app", RESOURCES, name);
            const bytes = readFileSync(file);
            bytes[4] ^= 1;
            writeFileSync(file, bytes);
          },
        });
        await refused(signer, /SIGN|GO_CORE_ARTIFACT_INVALID/u);
        expect(done).toBe(true);
        expect(signer.count("notarytool", "submit")).toBe(sent);
        expect(signer.count("stapler", "staple")).toBe(0);
      }
    },
  );

  it("never sends a lost submission again", async () => {
    for (const submit of [
      { status: 1, stdout: "", stderr: "connection lost" },
      { status: null, stdout: null, stderr: null },
      { status: 0, stdout: "not json", stderr: "" },
    ]) {
      await startOver();
      const first = scriptedSigner({ submit });
      await refused(first, "NOTARY_SUBMISSION_UNKNOWN");
      expect(first.count("notarytool", "submit")).toBe(1);
      expect(await readJSON(recordFile())).toMatchObject({
        state: "submitting",
        submissionId: null,
      });
      const second = scriptedSigner();
      await refused(second, "NOTARY_SUBMISSION_UNKNOWN");
      expect(second.calls).toEqual([]);
    }
  });

  it("goes on with a pending submission, and sends it once", async () => {
    await refused(
      scriptedSigner({ notary: ["In Progress"] }),
      `NOTARY_PENDING:${SUBMISSION}`,
    );
    const offline = scriptedSigner({ notary: [null] });
    await refused(offline, `NOTARY_STATUS_UNKNOWN:${SUBMISSION}`);
    const later = scriptedSigner();
    const artifact = await stage(later);
    expect(artifact.signing.notarySubmissionId).toBe(SUBMISSION);
    for (const signer of [offline, later]) {
      expect(signer.signed()).toEqual([]);
      expect(signer.count("notarytool", "submit")).toBe(0);
    }
  });

  it("names a submission in lower case, whatever the notary answers in", async () => {
    const submission = SUBMISSION.toUpperCase();
    await refused(
      scriptedSigner({ submission, notary: ["In Progress"] }),
      `NOTARY_PENDING:${SUBMISSION}`,
    );
    expect(await readJSON(recordFile())).toMatchObject({
      submissionId: SUBMISSION,
    });
    const artifact = await stage(scriptedSigner({ submission }));
    expect(artifact.signing.notarySubmissionId).toBe(SUBMISSION);
  });

  it("keeps a submission from standing for another package", async () => {
    await refused(
      scriptedSigner({ notary: ["In Progress"] }),
      "NOTARY_PENDING",
    );
    // Keep the candidate valid so the pending submission check sees a new tree.
    await fs.appendFile(
      path.join(app, RESOURCES, "THIRD_PARTY_NOTICES.txt"),
      "\nanother build",
    );
    await seal();
    const signer = scriptedSigner();
    await refused(signer, "NOTARY_RECORD_OF_ANOTHER_PACKAGE");
    expect(signer.calls).toEqual([]);
  });

  it("does not staple what the notary refused", async () => {
    const signer = scriptedSigner({ notary: ["Invalid"] });
    await refused(signer, "NOTARY_REFUSED:Invalid");
    expect(signer.count("stapler", "staple")).toBe(0);
  });

  it("is not signed until it is stapled, and staples again without a new submission", async () => {
    await refused(
      scriptedSigner({ staple: { status: 65, stdout: "", stderr: "" } }),
      "STAPLE_FAILED",
    );
    await refused(
      scriptedSigner({ staple: { status: 0, stdout: "", stderr: "" } }),
      "STAPLE_TICKET_MISSING",
    );
    await refused(
      scriptedSigner({
        after: (tool, [verb, target]) => {
          if (tool === "stapler" && verb === "staple")
            writeFileSync(path.join(target, "Contents/extra"), "x");
        },
      }),
      "STAPLE_CHANGED_THE_APP",
    );
    const signer = scriptedSigner();
    await stage(signer);
    expect(signer.count("notarytool", "submit")).toBe(0);
  });

  it("is done by one caller at a time, so nothing is sent twice", async () => {
    let arrived;
    let go;
    const admitted = new Promise((resolve) => (arrived = resolve));
    const paused = new Promise((resolve) => (go = resolve));
    const lost = { status: 1, stdout: "", stderr: "connection lost" };
    const second = scriptedSigner({ submit: lost });
    const slow = stage(second, {
      checkout: async () => {
        arrived();
        await paused;
        return checkout;
      },
    });
    const ended = expect(slow).rejects.toThrow("NOTARY_SUBMISSION_UNKNOWN");
    await admitted;
    const first = scriptedSigner({ submit: lost });
    await refused(first, "SIGNING_BUSY");
    expect(first.calls).toEqual([]);
    go();
    await ended;
    expect(second.count("notarytool", "submit")).toBe(1);
    const later = scriptedSigner();
    await refused(later, "NOTARY_SUBMISSION_UNKNOWN");
    expect(later.calls).toEqual([]);
    expect(await readJSON(recordFile())).toMatchObject({
      state: "submitting",
    });
  });

  it("refuses beside a live or an unknown owner, before it looks", async () => {
    const owner = await holdFileLock(`${work}.lock`);
    expect(owner.state).toBe("locked");
    await fs.mkdir(output);
    await expect(stage(scriptedSigner())).rejects.toThrow("SIGNING_BUSY");
    await fs.rmdir(output);
    await owner.release();
    await fs.rm(`${work}.lock`);
    await fs.mkdir(`${work}.lock`);
    await refused(scriptedSigner(), "SIGNING_LOCK_UNAVAILABLE");
  });

  it("writes over no submission record that appears meanwhile", async () => {
    const rival = '{"state":"submitted"}';
    const signer = scriptedSigner({
      after: (tool) => {
        if (tool === "ditto") writeFileSync(recordFile(), rival);
      },
    });
    await refused(signer, "NOTARY_RECORD_EXISTS");
    expect(signer.count("notarytool", "submit")).toBe(0);
    expect(readFileSync(recordFile(), "utf8")).toBe(rival);
  });

  // Its lock is gone without its knowledge, right after it read that there is no
  // record. The other run is through by the time it goes on.
  it("keeps the record of another run, and sends nothing after it", async () => {
    const lost = { status: 1, stdout: "", stderr: "connection lost" };
    let arrived;
    let go;
    const looked = new Promise((resolve) => (arrived = resolve));
    const paused = new Promise((resolve) => (go = resolve));
    const readFile = fs.readFile.bind(fs);
    let looks = 0;
    const read = vi.spyOn(fs, "readFile").mockImplementation(async (...all) => {
      const mine = String(all[0]).endsWith("notary.json") && ++looks === 1;
      try {
        return await readFile(...all);
      } finally {
        if (mine) {
          arrived();
          await paused;
        }
      }
    });
    try {
      const slow = scriptedSigner({ submit: lost });
      const ended = expect(stage(slow)).rejects.toThrow("NOTARY_RECORD_EXISTS");
      await looked;
      await fs.rm(`${work}.lock`);
      const quick = scriptedSigner({ submit: lost });
      await refused(quick, "NOTARY_SUBMISSION_UNKNOWN");
      expect(quick.count("notarytool", "submit")).toBe(1);
      const record = await readJSON(recordFile());
      go();
      await ended;
      expect(slow.count("notarytool", "submit")).toBe(0);
      expect(await readJSON(recordFile())).toEqual(record);
      // The bytes that were sent stay too, and nothing of the run that lost.
      expect(await fs.readdir(work)).toEqual([record.scratch]);
      const later = scriptedSigner();
      await refused(later, "NOTARY_SUBMISSION_UNKNOWN");
      expect(later.calls).toEqual([]);
    } finally {
      read.mockRestore();
    }
  });

  // The same loss, but the other run publishes and removes its own record, so the
  // name is free again.
  it("sends nothing when another run has published meanwhile", async () => {
    let arrived;
    let go;
    const looked = new Promise((resolve) => (arrived = resolve));
    const paused = new Promise((resolve) => (go = resolve));
    const slow = scriptedSigner();
    let looks = 0;
    const ended = expect(
      stage(slow, {
        checkout: async () => {
          if (++looks === 1) {
            arrived();
            await paused;
          }
          return checkout;
        },
      }),
    ).rejects.toThrow("SIGNED_OUTPUT_EXISTS");
    await looked;
    await fs.rm(`${work}.lock`);
    const quick = scriptedSigner();
    await stage(quick);
    const published = await treeDigest(output);
    go();
    await ended;
    expect(
      quick.count("notarytool", "submit") + slow.count("notarytool", "submit"),
    ).toBe(1);
    await expect(fs.lstat(recordFile())).rejects.toMatchObject({
      code: "ENOENT",
    });
    await expect(fs.lstat(work)).rejects.toMatchObject({ code: "ENOENT" });
    expect(await treeDigest(output)).toBe(published);
  });

  it("removes what an ended run left, unless its bytes were sent", async () => {
    const { pid } = spawnSync(process.execPath, ["-e", ""]);
    const of = (owner) => `run-${owner}-00000000-0000-4000-8000-000000000000`;
    for (const name of [of(pid), of(process.pid), "other"])
      await fs.mkdir(path.join(work, name), { recursive: true });
    await refused(
      scriptedSigner({ notary: ["In Progress"] }),
      `NOTARY_PENDING:${SUBMISSION}`,
    );
    const { scratch: sent } = await readJSON(recordFile());
    expect((await fs.readdir(work)).sort()).toEqual(
      [of(process.pid), "other", sent].sort(),
    );
    // The run that sent them is ended too by now.
    await fs.rename(path.join(work, sent), path.join(work, of(pid)));
    const record = await readJSON(recordFile());
    await fs.writeFile(recordFile(), json({ ...record, scratch: of(pid) }));
    await stage(scriptedSigner());
    expect((await fs.readdir(work)).sort()).toEqual(
      [of(process.pid), "other"].sort(),
    );
  });

  it("signs only the candidate of the selected checkout", async () => {
    const other = { ...checkout, commit: "d".repeat(40) };
    for (const [code, options] of [
      ["CANDIDATE_SOURCE_NOT_EXACT", { checkout: async () => other }],
      [
        "CANDIDATE_SOURCE_NOT_EXACT",
        { checkout: async () => ({ ...checkout, dirty: true }) },
      ],
      [
        "SIGNING_SOURCE_NOT_THE_CANDIDATE",
        { candidate: { ...candidate, artifactSha256: "0".repeat(64) } },
      ],
      [
        "SIGNING_SOURCE_NOT_THE_CANDIDATE",
        { candidate: { ...candidate, buildId: "0".repeat(64) } },
      ],
    ]) {
      const signer = scriptedSigner();
      await refused(signer, code, options);
      expect(signer.calls).toEqual([]);
    }
    // The checkout moves while the package is being signed.
    const answers = [checkout, other];
    const signer = scriptedSigner();
    await refused(signer, "CANDIDATE_SOURCE_NOT_EXACT", {
      checkout: async () => answers.shift(),
    });
    expect(signer.count("notarytool", "submit")).toBe(0);
  });

  it("blesses no change that a signing call made to another file", async () => {
    for (const name of [
      `${RESOURCES}/main.cjs`,
      `${RESOURCES}/build-manifest.json`,
      `${RESOURCES}/farol-backend`,
      `${RESOURCES}/THIRD_PARTY_NOTICES.txt`,
      `${RUNTIME}/Contents/Info.plist`,
      "Contents/Info.plist",
      "Contents/added",
    ])
      for (const signing of ["libffmpeg.dylib", "Farol.app"]) {
        await startOver();
        const signer = scriptedSigner({
          before: (tool, arguments_) => {
            if (
              tool !== "codesign" ||
              arguments_[0] !== "--force" ||
              !arguments_.at(-1).endsWith(`/${signing}`)
            )
              return;
            const file = path.join(scratch(), "Farol.app", name);
            let text = "";
            try {
              text = readFileSync(file, "latin1");
            } catch {
              // The one that is added.
            }
            writeFileSync(file, `${text}\n// changed`, "latin1");
          },
        });
        await refused(signer, "SIGNING_CHANGED_ANOTHER_FILE");
        expect(signer.count("notarytool", "submit")).toBe(0);
      }
  });

  it("publishes no app that changed during the last look", async () => {
    for (const name of [
      `${RESOURCES}/shell.html`,
      `${RESOURCES}/THIRD_PARTY_NOTICES.txt`,
      "Contents/CodeResources",
    ]) {
      await startOver();
      let done = false;
      const signer = scriptedSigner({
        after: (tool, arguments_) => {
          const target = arguments_.at(-1);
          // An inner signature is read after the outer one was verified.
          if (
            done ||
            tool !== "codesign" ||
            !target.includes("/result/Farol.app/") ||
            !target.endsWith("/tunnel-client")
          )
            return;
          done = true;
          writeFileSync(
            path.join(scratch(), "result/Farol.app", name),
            "changed",
          );
        },
      });
      await refused(signer, "SIGNED_APP_CHANGED");
      expect(done).toBe(true);
    }
  });

  it("publishes the declaration that was bound, not what replaced it", async () => {
    let bound;
    const signer = scriptedSigner({
      after: (tool, [verb]) => {
        if (tool !== "stapler" || verb !== "staple") return;
        const file = path.join(scratch(), "signed-derivative.json");
        bound = readFileSync(file, "utf8");
        writeFileSync(file, "{}");
      },
    });
    const artifact = await stage(signer);
    expect(
      await fs.readFile(path.join(output, "signed-derivative.json"), "utf8"),
    ).toBe(bound);
    expect(artifact.signing.derivativeSha256).toBe(sha256(bound));
  });

  it("tells a call without an answer from a refusal", async () => {
    const when = (tool, verb) => (called, arguments_) =>
      called === tool && arguments_[0] === verb ? "timeout" : null;
    await refused(
      scriptedSigner({ unanswered: when("codesign", "--force") }),
      "TOOL_UNANSWERED:codesign --force:timeout",
    );
    await refused(
      scriptedSigner({ unanswered: when("codesign", "-d") }),
      "TOOL_UNANSWERED:codesign -d:timeout",
    );
    await refused(
      scriptedSigner({ unanswered: when("notarytool", "submit") }),
      "NOTARY_SUBMISSION_UNKNOWN",
    );
    await startOver();
    // A wait without an answer is no answer about the package.
    await refused(
      scriptedSigner({
        unanswered: when("notarytool", "wait"),
        notary: ["In Progress"],
      }),
      `NOTARY_PENDING:${SUBMISSION}`,
    );
    await refused(
      scriptedSigner({ unanswered: when("notarytool", "info") }),
      `NOTARY_STATUS_UNKNOWN:${SUBMISSION}`,
    );
    await refused(
      scriptedSigner({ unanswered: when("stapler", "staple") }),
      "TOOL_UNANSWERED:stapler staple:timeout",
    );
    const last = scriptedSigner();
    await stage(last);
    expect(last.count("notarytool", "submit")).toBe(0);
  });

  it("replaces no earlier result", async () => {
    await fs.mkdir(output);
    const signer = scriptedSigner();
    await expect(stage(signer)).rejects.toThrow("SIGNED_OUTPUT_EXISTS");
    expect(signer.calls).toEqual([]);
  });
});

describe("a rehearsal", () => {
  const rehearse = (signer, options) =>
    stage(signer, { rehearse: true, notaryProfile: undefined, ...options });
  const absent = async (...targets) => {
    for (const target of targets)
      await expect(fs.lstat(target)).rejects.toMatchObject({ code: "ENOENT" });
  };
  const notary = (signer) =>
    signer.calls.filter(([tool]) => tool === "notarytool");

  it("leaves the signed app and its declaration, and asks the notary nothing", async () => {
    const before = await treeDigest(source);
    const signer = scriptedSigner();
    const result = await rehearse(signer);
    const signed = path.join(output, "Farol.app");
    expect(result).toEqual({
      rehearsal: true,
      signedTreeSha256: await treeDigest(signed),
      path: signed,
    });
    expect((await fs.readdir(output)).sort()).toEqual([
      "Farol.app",
      "signed-derivative.json",
    ]);
    expect(
      (await readJSON(path.join(output, "signed-derivative.json"))).signed,
    ).toBeDefined();
    expect(signer.signed()).toHaveLength(INNER_COMPONENTS.length + 1);
    expect(notary(signer)).toEqual([]);
    expect(signer.calls.filter(([tool]) => tool !== "codesign")).toEqual([]);
    await absent(recordFile(), work);
    expect(await treeDigest(source)).toBe(before);
  });

  it("is followed by an ordinary run that signs and submits once", async () => {
    await rehearse(scriptedSigner());
    await fs.rm(output, { recursive: true });
    const signer = scriptedSigner();
    const artifact = await stage(signer);
    expect(artifact.notarized).toBe(true);
    expect(signer.signed()).toHaveLength(INNER_COMPONENTS.length + 1);
    expect(signer.count("notarytool", "submit")).toBe(1);
  });

  it.each([
    ["both modes", ["--rehearse", "--notary-profile=farol-notary"]],
    ["neither mode", []],
    ["a repeated rehearsal", ["--rehearse", "--rehearse"]],
    ["a repeated profile", ["--notary-profile=one", "--notary-profile=two"]],
    ["a repeated identity", ["--rehearse", `--identity=${IDENTITY}`]],
    ["a value for the rehearsal", ["--rehearse=x"]],
  ])("is refused as a command with %s", (_name, arguments_) => {
    const result = spawnSync(
      process.execPath,
      ["tooling/sign-package.mjs", `--identity=${IDENTITY}`, ...arguments_],
      { encoding: "utf8" },
    );
    expect(result.status).toBe(1);
    expect(result.stderr).toBe("SIGNING_ARGUMENT_INVALID\n");
  });

  it("is taken as a command, and holds to the pinned team", () => {
    const result = spawnSync(
      process.execPath,
      ["tooling/sign-package.mjs", `--identity=${IDENTITY}`, "--rehearse"],
      { encoding: "utf8" },
    );
    expect(result.stderr).toBe("SIGNING_IDENTITY_REFUSED\n");
  });

  it("takes no notary profile", async () => {
    const signer = scriptedSigner();
    await refused(signer, "SIGNING_ARGUMENT_INVALID", { rehearse: true });
    expect(signer.calls).toEqual([]);
  });

  it.each([
    ["of a submission", '{"state":"submitted","scratch":"SENT"}'],
    ["that cannot be parsed", "not json"],
    ["that cannot be read", null],
  ])("is refused beside a record %s, and touches none", async (_name, text) => {
    const { pid } = spawnSync(process.execPath, ["-e", ""]);
    const sent = `run-${pid}-00000000-0000-4000-8000-000000000000`;
    await fs.mkdir(path.join(work, sent), { recursive: true });
    await fs.writeFile(path.join(work, sent, "kept"), "bytes");
    if (text === null) await fs.mkdir(recordFile());
    else await fs.writeFile(recordFile(), text.replace("SENT", sent));
    const signer = scriptedSigner();
    await expect(rehearse(signer)).rejects.toThrow(
      "REHEARSAL_BESIDE_SUBMISSION",
    );
    expect(signer.calls).toEqual([]);
    await absent(output);
    expect(await fs.readdir(work)).toEqual([sent]);
    expect(await fs.readdir(path.join(work, sent))).toEqual(["kept"]);
    if (text === null) expect(await fs.readdir(recordFile())).toEqual([]);
    else
      expect(await fs.readFile(recordFile(), "utf8")).toBe(
        text.replace("SENT", sent),
      );
  });

  it("publishes no app that changed before the last look", async () => {
    const rename = fs.rename.bind(fs);
    const moved = vi
      .spyOn(fs, "rename")
      .mockImplementation(async (from, to) => {
        await rename(from, to);
        if (String(to).endsWith("/result/Farol.app"))
          writeFileSync(path.join(to, RESOURCES, "shell.html"), "changed");
      });
    try {
      await expect(rehearse(scriptedSigner())).rejects.toThrow(
        "SIGNED_APP_CHANGED",
      );
    } finally {
      moved.mockRestore();
    }
    await absent(output, work);
  });

  it.each([
    [
      "the declaration changed",
      (result) =>
        writeFileSync(path.join(result, "signed-derivative.json"), "{}"),
    ],
    [
      "a file was added",
      (result) => writeFileSync(path.join(result, "extra"), "extra"),
    ],
  ])(
    "publishes nothing when %s after it was written",
    async (_name, change) => {
      const rename = fs.rename.bind(fs);
      let done = false;
      const moved = vi
        .spyOn(fs, "rename")
        .mockImplementation(async (from, to) => {
          await rename(from, to);
          if (String(to).endsWith("/result/signed-derivative.json")) {
            change(path.dirname(to));
            done = true;
          }
        });
      try {
        await expect(rehearse(scriptedSigner())).rejects.toThrow(
          "SIGNED_APP_CHANGED",
        );
      } finally {
        moved.mockRestore();
      }
      expect(done).toBe(true);
      await absent(output, work);
    },
  );

  it.each([
    ["SIGNING_LOCK_LOST", "the lock is lost", () => (lockFault.lost = true)],
    [
      "CANDIDATE_SOURCE_NOT_EXACT",
      "the checkout moved",
      () => (checkout = { ...checkout, dirty: true }),
    ],
  ])("ends in %s when %s before the last look", async (code, _, change) => {
    let looks = 0;
    await expect(
      rehearse(scriptedSigner(), {
        checkout: async () => {
          if (++looks === 2) await change();
          return checkout;
        },
      }),
    ).rejects.toThrow(code);
    expect(looks).toBe(2);
    await absent(output, work);
  });

  it("replaces no earlier result", async () => {
    await fs.mkdir(output);
    const signer = scriptedSigner();
    await expect(rehearse(signer)).rejects.toThrow("SIGNED_OUTPUT_EXISTS");
    expect(signer.calls).toEqual([]);
    await fs.rmdir(output);
    // One that appears meanwhile, which a rename would take when it is empty.
    let looks = 0;
    await expect(
      rehearse(scriptedSigner(), {
        checkout: async () => {
          if (++looks === 2) await fs.mkdir(output);
          return checkout;
        },
      }),
    ).rejects.toThrow("SIGNED_OUTPUT_EXISTS");
    expect(await fs.readdir(output)).toEqual([]);
    await absent(work);
  });

  it("removes its scratch folder when signing fails", async () => {
    const signer = scriptedSigner({ sign: () => null });
    await expect(rehearse(signer)).rejects.toThrow("SIGNATURE_MISSING");
    await absent(output, work, recordFile());
  });
});

describe("the unsigned package that is to be signed", () => {
  it.each([
    ["NATIVE_TOOLCHAIN_UNAPPROVED", () => ({ otherCompiler: true })],
    ["SIGNING_UPDATES_REQUIRED", () => ({ noUpdates: true })],
    [
      "UPDATES_NOTICE_MISSING",
      () => put(`${RESOURCES}/THIRD_PARTY_NOTICES.txt`, "other notices"),
    ],
    [
      "SIGNING_NATIVE_LAUNCHER_REQUIRED",
      () => put(LAUNCHER, SCRIPT_LAUNCHER, 0o755),
    ],
    [
      "SIGNING_VENDOR_RUNTIME_MISMATCH",
      () => put(`${RUNTIME}/Contents/Info.plist`, "other"),
    ],
    [
      "SIGNING_VENDOR_BYTES_MISMATCH:tunnel-client",
      () => put(`${RESOURCES}/tunnel-client`, program("other"), 0o700),
    ],
    [
      "SIGNING_PROGRAM_UNLISTED:Contents/Resources/app/extra",
      () => put(`${RESOURCES}/extra`, program("extra"), 0o700),
    ],
    [
      "SIGNED_VERSION_NOT_ABOVE_UNSIGNED",
      () => ({ identity: { version: LAST_UNSIGNED_RELEASE.version } }),
    ],
    ["SIGNING_HOST_DECLARATION_MISSING", () => ({ host: "nothing" })],
    [
      "SIGNING_SOURCE_NOT_UNSIGNED",
      () => ({ artifact: { signing: { kind: "developer-id" } } }),
    ],
    [
      "SIGNING_SOURCE_NOT_UNSIGNED",
      () => ({ artifact: { sourceDirty: true } }),
    ],
    [
      "SIGNING_SOURCE_DIGEST_MISMATCH",
      () => ({ artifact: { artifactSha256: "0".repeat(64) } }),
    ],
  ])("is refused: %s", async (code, change) => {
    await seal((await change()) ?? {});
    const signer = scriptedSigner();
    await refused(signer, code);
    expect(signer.count("notarytool", "submit")).toBe(0);
  });
});

describe("the updates of a package that is to be signed", () => {
  const other = Buffer.alloc(32, 2).toString("base64");
  it.each([
    ["SIGNING_UPDATES_KEY_MISMATCH", "the pinned ones", { updates: undefined }],
    [
      "SIGNING_UPDATES_KEY_MISMATCH",
      "another key",
      { updates: { ...feed, publicEdKey: other } },
    ],
    [
      "SIGNING_UPDATES_FEED_MISMATCH",
      "another feed",
      { updates: { ...feed, feedUrl: feed.feedUrl + "x" } },
    ],
  ])("is refused before any signature: %s, %s", async (code, _, options) => {
    const signer = scriptedSigner();
    await refused(signer, code, options);
    expect(signer.calls).toEqual([]);
  });
});

describe("the first signed version", () => {
  // The numbers are about the rule, so they do not move with the releases.
  const floor = { version: "0.5.34", buildVersion: "89" };
  it.each([
    ["equal version", "0.5.34", "90"],
    ["equal build", "0.5.35", "89"],
    ["lower version, higher build", "0.5.9", "100"],
    ["higher version, lower build", "0.6.0", "88"],
    ["beta", "0.6.0-owner.beta.1", "90"],
    ["no build", "0.6.0", undefined],
  ])("is refused with an %s", (_name, version, buildVersion) => {
    expect(() =>
      assertAboveLastUnsigned({ version, buildVersion }, floor),
    ).toThrow("SIGNED_VERSION_NOT_ABOVE_UNSIGNED");
  });
  it.each([
    ["0.5.35", "90"],
    ["0.5.100", "90"],
    ["0.6.0", "100"],
    ["1.0.0", "90"],
  ])("is taken above both: %s, build %s", (version, buildVersion) => {
    expect(() =>
      assertAboveLastUnsigned({ version, buildVersion }, floor),
    ).not.toThrow();
  });
  it("has a source version and build number above the pin", async () => {
    const { version, farolRelease } = await readJSON("package.json");
    expect(() =>
      assertAboveLastUnsigned({
        version,
        buildVersion: farolRelease.buildVersion,
      }),
    ).not.toThrow();
  });
});

describe("a call of an external tool", () => {
  const shell = (script, deadline = 10_000) =>
    toolRunner({
      shell: { command: "/bin/sh", prefix: ["-c", script], deadline },
    })("shell", []);
  it("has a status only when the tool gave one", () => {
    expect(shell("echo yes; echo no >&2; exit 3")).toEqual({
      status: 3,
      failure: null,
      stdout: "yes\n",
      stderr: "no\n",
    });
    expect(shell("exec sleep 30", 200)).toMatchObject({
      status: null,
      failure: "timeout",
    });
    expect(shell("kill -TERM $$")).toMatchObject({
      status: null,
      failure: "signal:SIGTERM",
    });
    expect(
      toolRunner({
        none: { command: "/nonexistent/tool", prefix: [], deadline: 1000 },
      })("none", []),
    ).toMatchObject({ status: null, failure: "not-run:ENOENT" });
  });
});

describe("the digests compiled into the host", () => {
  const raw = { size: 21099522, sha256: "a".repeat(64) };
  const signed = { size: 21109000, sha256: "b".repeat(64) };
  const row = ({ size, sha256: digest }) =>
    `{ size: ${size}, sha256: "${digest}" }`;
  it("change with their sizes, alone and in pairs", () => {
    const text = (value) => `x = ${row(value)}; y = "${value.sha256}";`;
    expect(rewriteHostDeclarations(text(raw), [{ raw, signed }])).toBe(
      text(signed),
    );
  });
  it("change for a tree, which has no size", () => {
    const tree = { sha256: raw.sha256 };
    const changed = { sha256: signed.sha256 };
    const text = (value) => `runtime: { treeSHA256: "${value.sha256}" }`;
    expect(
      rewriteHostDeclarations(text(tree), [{ raw: tree, signed: changed }]),
    ).toBe(text(changed));
  });
  it.each([
    ["MISSING", `y = "${raw.sha256}"`],
    ["UNKNOWN", `treeSHA256: "${raw.sha256}", y = "${raw.sha256}"`],
    [
      "AMBIGUOUS",
      `treeSHA256: "${raw.sha256}" }, { treeSHA256: "${raw.sha256}"`,
    ],
  ])("are refused for a tree when one is %s", (code, text) => {
    expect(() =>
      rewriteHostDeclarations(text, [
        { raw: { sha256: raw.sha256 }, signed: { sha256: signed.sha256 } },
      ]),
    ).toThrow(`SIGNING_HOST_DECLARATION_${code}`);
  });
  it.each([
    ["MISSING", `y = "${raw.sha256}"`],
    ["UNKNOWN", `x = ${row(raw)}; limit = ${raw.size};`],
    ["AMBIGUOUS", `x = ${row(raw)}; y = "${signed.sha256}"`],
  ])("are refused when one is %s", (code, text) => {
    expect(() => rewriteHostDeclarations(text, [{ raw, signed }])).toThrow(
      `SIGNING_HOST_DECLARATION_${code}`,
    );
  });
});
