import { verifyUpdates } from "./sparkle-package.mjs";
import fs from "node:fs/promises";
import path from "node:path";
import { isDeepStrictEqual } from "node:util";
import { requireTool, toolRunner } from "./apple-tools.mjs";
import { TREE_DIGEST_VERSION, treeDigest } from "./artifact-digest.mjs";
import { assertBuildIdentity } from "./build-identity-contract.mjs";
import { verifiedSignature } from "./code-signature.mjs";
import { verifyGoCoreArtifact } from "./go-core-artifact.mjs";
import {
  assertLauncherDeclaration,
  packagedManifest,
} from "./native-launcher.mjs";
import { ELECTRON_RUNTIME, signedRuntimeClosure } from "./runtime-contract.mjs";
import {
  TUNNEL_CLIENT,
  TUNNEL_CLIENT_NOTICES,
} from "../apps/desktop/computer/connector/command/client.ts";
import {
  SIGNED_DERIVATIVE_SCHEMA,
  parseSignedDerivativeProvenance,
  assertSignedDerivativeBinding,
} from "./signed-derivative-contract.mjs";
import {
  INNER_COMPONENTS,
  LAUNCHER,
  OUTER_COMPONENT,
  RESOURCES,
  RUNTIME,
  SIGNING_TEAM_ID,
  expectedSignature,
  pinnedTeam,
  assertAboveLastUnsigned,
} from "./signing-policy.mjs";
import {
  assertInventory,
  measure,
  measureBytes,
  measureTree,
  sha256,
  snapshotTree,
} from "./signing-tree.mjs";

export const SIGNED_PACKAGE_SCHEMA = 8;
export const TICKET = "Contents/CodeResources";
const COMPONENTS = [...INNER_COMPONENTS, OUTER_COMPONENT];

const resource = (name) => `${RESOURCES}/${name}`;
const CORE_PROGRAM = resource("farol-backend");
const HOST = resource("main.cjs");
const CORE = resource("core-artifact.json");
const MANIFEST = resource("build-manifest.json");
const IDENTITY = resource("build-identity.json");

const json = (value) => `${JSON.stringify(value, null, 2)}\n`;
const byPath = (left, right) => (left.path < right.path ? -1 : 1);
function requireValue(condition, code) {
  if (!condition) throw new Error(code);
}

export async function measureRawComponents(app) {
  const components = [];
  for (const component of COMPONENTS)
    components.push({
      path: component.path,
      role: component.role,
      raw: await measure(path.join(app, component.path)),
    });
  return components.sort(byPath);
}

export function rawRuntime(components) {
  const runtime = components.find((part) => part.path === RUNTIME);
  return {
    version: ELECTRON_RUNTIME.version,
    platform: ELECTRON_RUNTIME.platform,
    arch: ELECTRON_RUNTIME.arch,
    distributionAsset: ELECTRON_RUNTIME.distribution.asset,
    distributionSha256: ELECTRON_RUNTIME.distribution.sha256,
    extractedTree: runtime.raw,
  };
}

export function assertManifestTrue(manifest, entries) {
  for (const name of manifest.entries)
    requireValue(
      entries.get(resource(name))?.content === manifest.entrySha256[name],
      `SIGNING_ENTRY_DIGEST_FALSE:${name}`,
    );
}

/**
 * main.cjs has the size and digest of every program compiled in, and the digest
 * of the Electron runtime's tree, which has no size. Exactly these change to the
 * signed ones; undoing it has to give the bytes of the build.
 */
export function rewriteHostDeclarations(text, changes) {
  const substituteTree = (input, from, to) => {
    const named = new RegExp(`(\\btreeSHA256:\\s*")${from.sha256}(")`, "gu");
    const count = [...input.matchAll(named)].length;
    requireValue(count > 0, "SIGNING_HOST_DECLARATION_MISSING");
    requireValue(count === 1, "SIGNING_HOST_DECLARATION_AMBIGUOUS");
    const result = input.replace(named, `$1${to.sha256}$2`);
    requireValue(
      !result.includes(from.sha256),
      "SIGNING_HOST_DECLARATION_UNKNOWN",
    );
    return result;
  };
  const substitute = (input, from, to) => {
    if (from.size === undefined) return substituteTree(input, from, to);
    const paired = new RegExp(
      `(\\bsize:\\s*)${from.size}(,\\s*sha256:\\s*")${from.sha256}(")`,
      "gu",
    );
    let count = 0;
    const result = input.replace(paired, (_match, size, digest, end) => {
      count += 1;
      return `${size}${to.size}${digest}${to.sha256}${end}`;
    });
    requireValue(count > 0, "SIGNING_HOST_DECLARATION_MISSING");
    return result.replaceAll(from.sha256, to.sha256);
  };
  let rewritten = text;
  for (const { raw, signed } of changes) {
    requireValue(
      !text.includes(signed.sha256),
      "SIGNING_HOST_DECLARATION_AMBIGUOUS",
    );
    rewritten = substitute(rewritten, raw, signed);
  }
  for (const { raw } of changes)
    // The size of a program that stands alone is one this rule does not know.
    requireValue(
      raw.size === undefined ||
        raw.size < 1_000_000 ||
        !new RegExp(`\\b${raw.size}\\b`, "u").test(rewritten),
      "SIGNING_HOST_DECLARATION_UNKNOWN",
    );
  let restored = rewritten;
  for (const { raw, signed } of [...changes].reverse())
    restored = substitute(restored, signed, raw);
  requireValue(restored === text, "SIGNING_HOST_DECLARATION_IRREVERSIBLE");
  return rewritten;
}

/**
 * Reads the signed app again, from its bytes and its signatures alone. Every
 * hash in it has to be true, every signature the one of the policy, and the
 * whole of it `tree`, also after the last look.
 */
async function observe({ run, app, team, stapled, treeSha256 }, tree) {
  const { digest, entries, bytes } = await snapshotTree(app, [
    MANIFEST,
    IDENTITY,
    HOST,
  ]);
  requireValue(digest === tree, "SIGNED_APP_CHANGED");
  const manifest = JSON.parse(bytes.get(MANIFEST).toString("utf8"));
  assertManifestTrue(manifest, entries);
  const sparkle = await verifyUpdates(app, manifest, true, treeSha256);
  await assertInventory(app);
  const identity = assertBuildIdentity(
    JSON.parse(bytes.get(IDENTITY).toString("utf8")),
  );
  requireValue(
    manifest.buildId === identity.buildId && manifest.launcher === undefined,
    "SIGNED_MANIFEST_INVALID",
  );
  await verifyGoCoreArtifact(
    path.join(app, RESOURCES),
    manifest.core,
    identity,
  );
  if (stapled) {
    requireValue(
      entries.get(TICKET)?.kind === "file" && entries.get(TICKET).size > 0,
      "STAPLE_TICKET_MISSING",
    );
    requireTool(run, "stapler", ["validate", app], "STAPLE_INVALID");
  }
  const outerSignature = verifiedSignature(
    run,
    app,
    expectedSignature(OUTER_COMPONENT, team),
  );
  requireTool(
    run,
    "codesign",
    [
      "--verify",
      "--deep",
      "--strict",
      "-R=" + outerSignature.designatedRequirement,
      app,
    ],
    "SIGNATURE_INVALID",
  );
  const components = [];
  for (const component of COMPONENTS) {
    const target = path.join(app, component.path);
    components.push({
      path: component.path,
      signed: await measure(target),
      signature:
        component === OUTER_COMPONENT
          ? outerSignature
          : verifiedSignature(run, target, expectedSignature(component, team)),
    });
  }
  // The declaration predates the ticket. Omit just that file from its
  // measurement without moving anything in the package under review.
  const preTicket = stapled
    ? await treeDigest(app, {
        ...fs,
        readdir: async (directory, options) => {
          const names = await fs.readdir(directory, options);
          return directory === path.join(app, "Contents")
            ? names.filter((entry) => entry.name !== "CodeResources")
            : names;
        },
      })
    : digest;
  requireValue((await measureTree(app)).sha256 === tree, "SIGNED_APP_CHANGED");
  return {
    signed: {
      appTree: {
        kind: "tree",
        version: TREE_DIGEST_VERSION,
        sha256: preTicket,
      },
      components: components.sort(byPath),
      outerSignature,
    },
    manifest,
    sparkle,
    identity,
    entries,
    bytes,
  };
}

/** Raw bytes, policy and what macOS sees now, held against one declaration. */
export async function bind(
  {
    run = toolRunner(),
    app,
    source,
    team = SIGNING_TEAM_ID,
    stapled = false,
    rawSource,
    treeSha256,
  },
  tree,
  declaration,
) {
  pinnedTeam(team);
  const observation = await observe(
    { run, app, team, stapled, treeSha256 },
    tree,
  );
  const observed = observation.signed;
  const trustedRaw =
    source?.raw ?? rawExpectations(declaration.raw, observation, rawSource);
  return assertSignedDerivativeBinding(
    declaration ?? {
      schema: SIGNED_DERIVATIVE_SCHEMA,
      stage: "signed-pre-notarization",
      raw: source.raw,
      signed: observed,
    },
    {
      trustedRaw,
      signaturePolicy: {
        outer: expectedSignature(OUTER_COMPONENT, team),
        components: COMPONENTS.map((component) => ({
          path: component.path,
          signature: expectedSignature(component, team),
        })).sort(byPath),
      },
      observedSigned: {
        ...observed,
        // verifiedSignature throws for anything but a valid signature.
        outerStrictVerification: "valid",
        components: observed.components.map((component) => ({
          ...component,
          strictVerification: "valid",
        })),
      },
    },
  );
}

// Recover the original build manifest from the sealed one. The host reversal
// also checks every compiled size/digest pair against the signed files, and the
// compiled digest of the runtime against the signed tree: the host refuses to
// start on any other.
function rawExpectations(
  raw,
  { signed, manifest, identity, entries, bytes, sparkle },
  rawSource,
) {
  const rawComponents = rawSource?.components;
  const { rawLauncher, rawUpdates, updates, ...rest } = manifest;
  requireValue(
    rawUpdates?.framework?.files &&
      updates &&
      isDeepStrictEqual(
        {
          ...updates,
          framework: {
            ...updates.framework,
            files: rawUpdates.framework.files,
          },
        },
        rawUpdates,
      ),
    "SIGNED_UPDATES_MISMATCH",
  );
  assertLauncherDeclaration(rawLauncher);
  // Only the backend needs a proposed raw digest. It must recover both
  // compiled declarations and the original build manifest. Nested Electron
  // digests have no separate pin outside the reviewed distribution tree.
  const component = (name) => {
    const part = (rawComponents ?? raw.components).find(
      (part) => part.path === name,
    );
    requireValue(part, "SIGNED_DERIVATIVE_RAW_MISMATCH");
    return part.raw;
  };
  const rawBinary = (name) => {
    if (name === resource(TUNNEL_CLIENT.entry))
      return { size: TUNNEL_CLIENT.size, sha256: TUNNEL_CLIENT.sha256 };
    const { size, sha256 } = component(name);
    return { size, sha256 };
  };
  const entrySha256 = { ...manifest.entrySha256 };
  const core = {
    ...manifest.core,
    binary: { ...manifest.core.binary, ...rawBinary(CORE_PROGRAM) },
  };
  const rawCore = measureBytes(Buffer.from(json(core)));
  const changes = [CORE_PROGRAM, resource(TUNNEL_CLIENT.entry), CORE].map(
    (name) => {
      const { size, content } = entries.get(name);
      const original = name === CORE ? rawCore : rawBinary(name);
      entrySha256[path.basename(name)] = original.sha256;
      return { raw: { size, sha256: content }, signed: original };
    },
  );
  const runtime = signed.components.find((part) => part.path === RUNTIME);
  changes.push({
    raw: { sha256: runtime.signed.sha256 },
    signed: { sha256: ELECTRON_RUNTIME.extractedTreeDigest },
  });
  const host = rewriteHostDeclarations(
    bytes.get(HOST).toString("utf8"),
    changes,
  );
  requireValue(
    Buffer.from(
      rewriteHostDeclarations(
        host,
        changes.map(({ raw, signed }) => ({ raw: signed, signed: raw })),
      ),
    ).equals(bytes.get(HOST)),
    "SIGNING_HOST_DECLARATION_IRREVERSIBLE",
  );
  entrySha256["main.cjs"] = sha256(host);
  const original = packagedManifest(
    { ...rest, core, entrySha256, launcher: rawLauncher },
    true,
    rawUpdates,
  );
  const manifestBytes = Buffer.from(json(original));
  const components = COMPONENTS.map(({ path, role }) => {
    let digest;
    if (path === LAUNCHER)
      digest = {
        kind: "file",
        size: rawLauncher.size,
        sha256: rawLauncher.sha256,
      };
    else if (path === RUNTIME)
      digest = {
        kind: "tree",
        version: TREE_DIGEST_VERSION,
        sha256: ELECTRON_RUNTIME.extractedTreeDigest,
      };
    else if (path === CORE_PROGRAM || path === resource(TUNNEL_CLIENT.entry))
      digest = { kind: "file", ...rawBinary(path) };
    else if (role === "sparkle-code") digest = sparkle.get(path);
    else digest = component(path);
    return { path, role, raw: digest };
  }).sort(byPath);

  if (rawSource) {
    requireValue(
      manifestBytes.equals(rawSource.manifestBytes) &&
        isDeepStrictEqual(components, rawSource.components) &&
        isDeepStrictEqual(identity, rawSource.buildIdentity) &&
        manifest.inputLedgerSha256 === rawSource.inputLedgerSha256,
      "SIGNED_DERIVATIVE_RAW_MISMATCH",
    );
  }
  return {
    buildIdentity: identity,
    buildManifestSha256: sha256(manifestBytes),
    inputLedgerSha256: manifest.inputLedgerSha256,
    runtime: rawRuntime(components),
    components,
  };
}

export function assertSignedIdentity(artifact, team = SIGNING_TEAM_ID) {
  const signing = artifact.signing;
  const invalid = "PACKAGE_SIGNING_IDENTITY_INVALID";
  const hash = (value) =>
    typeof value === "string" && /^[a-f0-9]{64}$/u.test(value);
  requireValue(
    artifact.schema === SIGNED_PACKAGE_SCHEMA &&
      signing?.kind === "developer-id" &&
      artifact.notarized === true &&
      !Object.hasOwn(artifact, "teamId") &&
      signing.runtimeBytes === "signed-vendor-derivative" &&
      signing.identifier === OUTER_COMPONENT.identifier &&
      typeof signing.teamId === "string" &&
      /^[A-Z0-9]{10}$/u.test(signing.teamId) &&
      hash(signing.derivativeSha256) &&
      typeof signing.notarySubmissionId === "string" &&
      /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/u.test(
        signing.notarySubmissionId,
      ) &&
      Object.keys(signing).length === 6 &&
      !Object.hasOwn(artifact, "electronSourceSha256") &&
      hash(artifact.rawArtifactSha256) &&
      hash(artifact.rawElectronTreeSha256) &&
      isDeepStrictEqual(
        artifact.runtime,
        signedRuntimeClosure(ELECTRON_RUNTIME, RUNTIME),
      ),
    invalid,
  );
  requireValue(
    typeof team === "string" && signing.teamId === pinnedTeam(team),
    invalid,
  );
  assertAboveLastUnsigned(artifact);
  requireValue(
    artifact.rawElectronTreeSha256 === ELECTRON_RUNTIME.extractedTreeDigest,
    "PACKAGE_ELECTRON_SOURCE_MISMATCH",
  );
}

// Read the manifest and identity from the same tree that the unsigned
// verifier accepted. Fence the separate component measurements with that digest.
async function measureRawSource(app, expectedDigest) {
  const { digest, bytes } = await snapshotTree(app, [MANIFEST, IDENTITY]);
  requireValue(digest === expectedDigest, "PACKAGE_RAW_DIGEST_MISMATCH");
  const manifestBytes = bytes.get(MANIFEST);
  const manifest = JSON.parse(manifestBytes.toString("utf8"));
  await assertInventory(app);
  const components = await measureRawComponents(app);
  requireValue(
    rawRuntime(components).extractedTree.sha256 ===
      ELECTRON_RUNTIME.extractedTreeDigest,
    "PACKAGE_ELECTRON_SOURCE_MISMATCH",
  );
  requireValue(
    (await measureTree(app)).sha256 === digest,
    "PACKAGE_RAW_DIGEST_MISMATCH",
  );
  return {
    manifestBytes,
    buildIdentity: assertBuildIdentity(
      JSON.parse(bytes.get(IDENTITY).toString("utf8")),
    ),
    inputLedgerSha256: manifest.inputLedgerSha256,
    components,
  };
}

export async function verifySignedPackage({
  artifact,
  appPath,
  team = SIGNING_TEAM_ID,
  run,
  rawAppPath,
  treeSha256,
  derivativePath = path.join(path.dirname(appPath), "signed-derivative.json"),
}) {
  assertSignedIdentity(artifact, team);
  const file = await fs.lstat(derivativePath);
  requireValue(
    file.isFile() &&
      file.nlink === 1 &&
      file.size > 0 &&
      file.size <= 1024 * 1024,
    "SIGNED_DERIVATIVE_FILE_INVALID",
  );
  const bytes = await fs.readFile(derivativePath);
  requireValue(
    sha256(bytes) === artifact.signing.derivativeSha256,
    "SIGNED_DERIVATIVE_DIGEST_MISMATCH",
  );
  const declaration = parseSignedDerivativeProvenance(
    JSON.parse(bytes.toString("utf8")),
  );
  const rawSource = rawAppPath
    ? await measureRawSource(rawAppPath, artifact.rawArtifactSha256)
    : undefined;
  const bound = await bind(
    { run, app: appPath, team, stapled: true, rawSource, treeSha256 },
    artifact.artifactSha256,
    declaration,
  );
  requireValue(
    bound.raw.buildIdentity.buildId === artifact.buildId,
    "PACKAGE_BUILD_IDENTITY_MISMATCH",
  );
  return bound.signed.components.find((part) => part.path === RUNTIME).signed
    .sha256;
}

export async function verifySignedTunnelClient(directory) {
  const target = path.join(directory, TUNNEL_CLIENT.entry);
  const stat = await fs.lstat(target);
  requireValue(
    stat.isFile() && stat.nlink === 1 && stat.size <= 128 * 1024 * 1024,
    "BUNDLED_TUNNEL_CLIENT_INVALID",
  );
  const bytes = await fs.readFile(target);
  requireValue(
    bytes.length === stat.size &&
      (stat.mode & 0o111) !== 0 &&
      (stat.mode & 0o022) === 0 &&
      bytes.length >= 8 &&
      bytes.readUInt32LE(0) === 0xfeedfacf &&
      bytes.readUInt32LE(4) === 0x0100000c,
    "BUNDLED_TUNNEL_CLIENT_INVALID",
  );
  for (const notice of TUNNEL_CLIENT_NOTICES) {
    const file = path.join(directory, notice.entry);
    const info = await fs.lstat(file);
    requireValue(
      info.isFile() &&
        info.nlink === 1 &&
        info.size <= 256 * 1024 &&
        sha256(await fs.readFile(file)) === notice.sha256,
      "BUNDLED_TUNNEL_CLIENT_INVALID",
    );
  }
}
