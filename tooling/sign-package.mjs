import {
  verifyUpdates,
  frameworkInventory,
  frameworkPath,
} from "./sparkle-package.mjs";
import { spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { answered, requireTool, toolRunner } from "./apple-tools.mjs";
import { assertBuildIdentity } from "./build-identity-contract.mjs";
import {
  assertCanonicalArtifactPath,
  assertExactSourceIdentity,
  candidatePaths,
} from "./candidate-contract.mjs";
import { verifiedSignature } from "./code-signature.mjs";
import { holdFileLock } from "./file-lock.mjs";
import { verifyGoCoreArtifact } from "./go-core-artifact.mjs";
import { isDeclaredLauncher } from "./native-launcher.mjs";
import { pinnedUpdates } from "./release-assets.mjs";
import {
  SCRATCH,
  forgetSubmission,
  readSubmission,
  settle,
  submit,
  writeDurably,
} from "./notary-submission.mjs";
import {
  ELECTRON_RUNTIME,
  assertRuntimeClosure,
  signedRuntimeClosure,
} from "./runtime-contract.mjs";
import {
  INNER_COMPONENTS,
  LAUNCHER,
  OUTER_COMPONENT,
  RESOURCES,
  RUNTIME,
  SIGNING_TEAM_ID,
  assertAboveLastUnsigned,
  entitlementsPlist,
  expectedSignature,
  pinnedTeam,
  signingIdentity,
} from "./signing-policy.mjs";
import {
  assertInventory,
  assertOnlyChanged,
  copyApp,
  measureBytes,
  measureFile,
  measureTree,
  sealOf,
  sha256,
  snapshotTree,
} from "./signing-tree.mjs";
import { sourceIdentity } from "./source-identity.mjs";

import {
  TICKET,
  measureRawComponents,
  rawRuntime,
  SIGNED_PACKAGE_SCHEMA,
  assertManifestTrue,
  bind,
  rewriteHostDeclarations,
} from "./signed-package.mjs";

export { SIGNED_PACKAGE_SCHEMA, rewriteHostDeclarations };

// The signing stage: an unsigned package becomes a signed, notarized and
// stapled one. The order and its reasons are in
// docs/reference/modules/release/signed-package.md. Every external tool is
// called through `run`, and only the last step gives the result its name.
const PROGRAMS = ["farol-backend", "tunnel-client"];
const COMPONENTS = [...INNER_COMPONENTS, OUTER_COMPONENT];

const resource = (name) => `${RESOURCES}/${name}`;
const HOST = resource("main.cjs");
const CORE = resource("core-artifact.json");
const MANIFEST = resource("build-manifest.json");
const IDENTITY = resource("build-identity.json");

const json = (value) => `${JSON.stringify(value, null, 2)}\n`;
const readJSON = async (file) => JSON.parse(await fs.readFile(file, "utf8"));
const same = (left, right) => JSON.stringify(left) === JSON.stringify(right);
function requireValue(condition, code) {
  if (!condition) throw new Error(code);
}
async function exists(target) {
  try {
    await fs.lstat(target);
    return true;
  } catch (error) {
    if (error.code !== "ENOENT") throw error;
    return false;
  }
}

/**
 * The unsigned package, proven against the build that was asked for and the
 * pins that signing makes unreadable. What it returns is the raw side of all
 * that follows: nothing reads the package a second time.
 */
async function readUnsigned(directory, candidate, vendor, treeSha256, updates) {
  const app = path.join(directory, "Farol.app");
  const artifact = await readJSON(path.join(directory, "artifact.json"));
  requireValue(
    artifact.schema === 7 &&
      artifact.signing?.kind === "unsigned" &&
      artifact.notarized === false &&
      artifact.sourceDirty === false,
    "SIGNING_SOURCE_NOT_UNSIGNED",
  );
  const { digest, entries, bytes } = await snapshotTree(app, [
    HOST,
    CORE,
    MANIFEST,
    IDENTITY,
    LAUNCHER,
  ]);
  requireValue(
    digest === artifact.artifactSha256,
    "SIGNING_SOURCE_DIGEST_MISMATCH",
  );
  requireValue(
    digest === candidate.artifactSha256 &&
      artifact.buildId === candidate.buildId,
    "SIGNING_SOURCE_NOT_THE_CANDIDATE",
  );
  const document = (name) => {
    requireValue(bytes.has(name), `SIGNING_SOURCE_INCOMPLETE:${name}`);
    return JSON.parse(bytes.get(name).toString("utf8"));
  };
  const manifest = document(MANIFEST);
  const identity = assertBuildIdentity(document(IDENTITY));
  requireValue(
    manifest.schema === 4 &&
      manifest.buildId === identity.buildId &&
      ["buildId", "version", "buildVersion"].every(
        (key) => artifact[key] === identity[key],
      ) &&
      ["sourceCommit", "sourceTreeDigest"].every(
        (key) => artifact[key] === identity[key],
      ),
    "SIGNING_SOURCE_BUILD_MISMATCH",
  );
  assertAboveLastUnsigned(identity);
  requireValue(
    manifest.launcher !== undefined &&
      bytes.has(LAUNCHER) &&
      isDeclaredLauncher(bytes.get(LAUNCHER), manifest.launcher),
    "SIGNING_NATIVE_LAUNCHER_REQUIRED",
  );
  requireValue(manifest.updates, "SIGNING_UPDATES_REQUIRED");
  // The check below holds Info.plist to these two values.
  await verifyUpdates(app, manifest, false, treeSha256);
  requireValue(
    manifest.updates.publicEdKey === updates.publicEdKey,
    "SIGNING_UPDATES_KEY_MISMATCH",
  );
  requireValue(
    manifest.updates.feedUrl === updates.feedUrl,
    "SIGNING_UPDATES_FEED_MISMATCH",
  );
  await verifyGoCoreArtifact(
    path.join(app, RESOURCES),
    manifest.core,
    identity,
  );
  requireValue(
    same(document(CORE), manifest.core),
    "SIGNING_SOURCE_BUILD_MISMATCH",
  );
  assertManifestTrue(manifest, entries);
  assertRuntimeClosure(artifact.runtime, ELECTRON_RUNTIME, RUNTIME);
  requireValue(
    artifact.electronSourceSha256 === vendor.runtimeTree,
    "SIGNING_VENDOR_RUNTIME_MISMATCH",
  );
  requireValue(
    entries.get(resource("tunnel-client"))?.content === vendor["tunnel-client"],
    "SIGNING_VENDOR_BYTES_MISMATCH:tunnel-client",
  );
  await assertInventory(app);
  const components = await measureRawComponents(app);
  const runtime = components.find((component) => component.path === RUNTIME);
  requireValue(
    runtime.raw.sha256 === vendor.runtimeTree,
    "SIGNING_VENDOR_RUNTIME_MISMATCH",
  );
  // The parts above were measured apart from the whole.
  requireValue(
    (await measureTree(app)).sha256 === digest,
    "SIGNING_SOURCE_CHANGED",
  );
  return {
    app,
    artifact,
    manifest,
    identity,
    entries,
    host: bytes.get(HOST),
    raw: {
      buildIdentity: identity,
      buildManifestSha256: entries.get(MANIFEST).content,
      inputLedgerSha256: manifest.inputLedgerSha256,
      runtime: rawRuntime(components),
      components,
    },
  };
}

/**
 * The manifests inside the app, after its programs and before its seal. They
 * come from the raw bytes that were admitted, never from the staged files.
 */
async function writeInnerManifests(app, source, signed) {
  const { entries, manifest, identity, host } = source;
  const rawOf = (name) => {
    const { size, content } = entries.get(name);
    return { size, sha256: content };
  };
  for (const name of [HOST, CORE, MANIFEST])
    requireValue(
      (await measureFile(path.join(app, name))).sha256 === rawOf(name).sha256,
      `SIGNING_CHANGED_ANOTHER_FILE:${name}`,
    );
  const write = async (name, text) => {
    const bytes = Buffer.from(text, "utf8");
    await fs.writeFile(path.join(app, name), bytes);
    signed.set(name, measureBytes(bytes));
  };
  const backend = signed.get(resource("farol-backend"));
  const core = {
    ...manifest.core,
    binary: {
      ...manifest.core.binary,
      size: backend.size,
      sha256: backend.sha256,
    },
  };
  await write(CORE, json(core));
  await verifyGoCoreArtifact(path.join(app, RESOURCES), core, identity);
  await write(
    HOST,
    rewriteHostDeclarations(host.toString("utf8"), [
      ...[...PROGRAMS.map(resource), CORE].map((name) => ({
        raw: rawOf(name),
        signed: signed.get(name),
      })),
      {
        raw: { sha256: source.raw.runtime.extractedTree.sha256 },
        signed: {
          sha256: (await measureTree(path.join(app, RUNTIME))).sha256,
        },
      },
    ]),
  );
  const entrySha256 = { ...manifest.entrySha256 };
  for (const name of [...PROGRAMS, "core-artifact.json", "main.cjs"]) {
    requireValue(
      Object.hasOwn(entrySha256, name),
      `SIGNING_ENTRY_UNDECLARED:${name}`,
    );
    entrySha256[name] = signed.get(resource(name)).sha256;
  }
  // The launcher is signed after this file, which can only name it as built.
  const { launcher: rawLauncher, ...rest } = manifest;
  const rawUpdates = manifest.updates;
  const files = await frameworkInventory(path.join(app, frameworkPath));
  const updates = {
    ...rawUpdates,
    framework: { ...rawUpdates.framework, files },
  };
  await write(
    MANIFEST,
    json({ ...rest, core, entrySha256, rawLauncher, updates, rawUpdates }),
  );
}

/** Signs one component and notes the bytes that it got in `signed`. */
async function sign({ run, app, work, source, signed, identity, team }, part) {
  const target = part === OUTER_COMPONENT ? app : path.join(app, part.path);
  const executable = path.join(app, part.executable);
  requireValue(
    (await measureFile(executable)).sha256 ===
      source.entries.get(part.executable).content,
    `SIGNING_CHANGED_ANOTHER_FILE:${part.executable}`,
  );
  const expected = expectedSignature(part, team);
  const entitlements = path.join(work, "entitlements.plist");
  if (part.entitlements.length > 0)
    await fs.writeFile(entitlements, entitlementsPlist(part.entitlements));
  requireTool(
    run,
    "codesign",
    [
      "--force",
      "--sign",
      identity,
      "--timestamp",
      "--options",
      "runtime",
      "--identifier",
      part.identifier,
      `-r=designated => ${expected.designatedRequirement}`,
      ...(part.entitlements.length > 0 ? ["--entitlements", entitlements] : []),
      target,
    ],
    `SIGNING_FAILED:${part.path}`,
  );
  await fs.chmod(executable, source.entries.get(part.executable).mode);
  signed.set(part.executable, await measureFile(executable));
  verifiedSignature(run, target, expected);
  const seal = sealOf(part);
  if (seal !== null) signed.set(seal, await measureFile(path.join(app, seal)));
}

/** Signs a private copy. Returns the digest of exactly what was meant. */
async function signCopy(context) {
  const { app, source, signed } = context;
  await copyApp(source.app, app);
  const changes = () =>
    [...signed].map(([name, { sha256: digest }]) => [name, digest]);
  requireValue(
    (await measureTree(app)).sha256 === source.artifact.artifactSha256,
    "SIGNING_COPY_MISMATCH",
  );
  for (const component of INNER_COMPONENTS) await sign(context, component);
  await writeInnerManifests(app, source, signed);
  await assertOnlyChanged(app, source.entries, changes());
  await sign(context, OUTER_COMPONENT);
  return assertOnlyChanged(app, source.entries, changes());
}

/** Staples a copy and proves that the ticket is all that was added. */
async function staple(run, app, stapled, signedTree) {
  await copyApp(app, stapled);
  requireTool(run, "stapler", ["staple", stapled], "STAPLE_FAILED");
  const ticket = path.join(stapled, TICKET);
  requireValue(await exists(ticket), "STAPLE_TICKET_MISSING");
  const { sha256: stamp } = await measureFile(ticket);
  const aside = `${stapled}.ticket`;
  await fs.rename(ticket, aside);
  const { sha256: without } = await measureTree(stapled);
  await fs.rename(aside, ticket);
  requireValue(without === signedTree, "STAPLE_CHANGED_THE_APP");
  const { digest, entries } = await snapshotTree(stapled);
  requireValue(entries.get(TICKET).content === stamp, "SIGNED_APP_CHANGED");
  return digest;
}

const VENDOR = async () => ({
  runtimeTree: ELECTRON_RUNTIME.extractedTreeDigest,
  "tunnel-client": (
    await import("../apps/desktop/computer/connector/command/client.ts")
  ).TUNNEL_CLIENT.sha256,
});

/**
 * Makes `output` from the unsigned package in `source`. `candidate` is the
 * digest and build ID that were asked for, `checkout` reads the identity of the
 * selected sources. `work` has a scratch folder for each run. Once a package was
 * submitted, its record, beside `work`, names the folder with the bytes, and a new
 * call goes on with them. The caller of `work` is alone from the first look at it
 * until the end: a lock beside it, which no step here removes. A run whose lock was
 * lost without its knowledge still removes nothing of another run.
 *
 * With `rehearse`, no profile is taken, nothing is submitted and `output` gets the
 * signed app and its declaration only, which is no signed package.
 */
export async function signPackage(options) {
  const {
    work,
    output,
    identity,
    notaryProfile,
    rehearse = false,
    team = SIGNING_TEAM_ID,
    updates = pinnedUpdates(),
    run: tools = toolRunner(),
  } = options;
  pinnedTeam(team);
  signingIdentity(identity, team);
  if (rehearse)
    requireValue(notaryProfile === undefined, "SIGNING_ARGUMENT_INVALID");
  else
    requireValue(
      /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/u.test(notaryProfile ?? ""),
      "NOTARY_PROFILE_INVALID",
    );
  const run = rehearse ? withoutNotary(tools) : tools;
  await fs.mkdir(path.dirname(work), { recursive: true });
  const lock = await holdFileLock(`${work}.lock`);
  requireValue(lock.state !== "busy", "SIGNING_BUSY");
  requireValue(lock.state === "locked", "SIGNING_LOCK_UNAVAILABLE");
  try {
    return await (rehearse ? rehearseAlone : signAlone)({
      ...options,
      team,
      updates,
      run,
      profile: notaryProfile,
      vendor: options.vendor ?? (await VENDOR()),
      output,
      alone: async () =>
        requireValue(!(await lock.lost()), "SIGNING_LOCK_LOST"),
    });
  } finally {
    await lock.release();
  }
}

/** A guard behind the rehearsal, which has no step that calls the notary. */
const withoutNotary =
  (run) =>
  (tool, ...rest) => {
    requireValue(tool !== "notarytool", "REHEARSAL_SUBMITTED_NOTHING");
    return run(tool, ...rest);
  };

function ended(pid) {
  try {
    process.kill(pid, 0);
    return false;
  } catch (error) {
    return error.code === "ESRCH";
  }
}

/** The scratch folder that the record of a submission names, whoever wrote it, null
 * without a record and undefined when that is not known. */
async function submittedFrom(file) {
  try {
    return (await readJSON(file)).scratch;
  } catch (error) {
    return error.code === "ENOENT" ? null : undefined;
  }
}

/** Removes what killed runs left. The record is read after they are found ended, so
 * one that was submitted is known by then. */
async function removeEnded(work, file) {
  const names = (await fs.readdir(work)).filter((name) => {
    const pid = SCRATCH.exec(name)?.[1];
    return pid !== undefined && ended(Number(pid));
  });
  const submitted = await submittedFrom(file);
  if (submitted === undefined) return;
  for (const name of names)
    if (name !== submitted)
      await fs.rm(path.join(work, name), { recursive: true, force: true });
}

const scratchOf = (work) =>
  path.join(work, `run-${process.pid}-${randomUUID()}`);

async function signAlone(options) {
  const { work } = options;
  const file = `${work}.notary.json`;
  const scratch = scratchOf(work);
  try {
    return await signIn({ ...options, file, scratch });
  } finally {
    // Unless its bytes were sent, what this run made is only waste.
    const submitted = await submittedFrom(file);
    if (submitted !== undefined && submitted !== path.basename(scratch))
      await fs.rm(scratch, { recursive: true, force: true });
    // Only when no other run has anything in it.
    await fs.rmdir(work).catch(() => undefined);
  }
}

/**
 * The unsigned package read and, unless `earlier` gives the record of a
 * submission, a copy of it signed and bound in `scratch`.
 */
async function signUnsigned(options, earlier) {
  const { run, work, file, scratch, checkout, treeSha256, updates } = options;
  const source = await readUnsigned(
    options.source,
    options.candidate,
    options.vendor,
    treeSha256,
    updates,
  );
  const assertSource = async () =>
    assertExactSourceIdentity(await checkout(), source.artifact);
  await assertSource();
  const record = await earlier(source);
  await fs.mkdir(work, { recursive: true, mode: 0o700 });
  await removeEnded(work, file);
  await fs.mkdir(scratch, { mode: 0o700 });
  if (record !== null) return { source, assertSource, record };
  const app = path.join(scratch, "Farol.app");
  const context = {
    ...options,
    run,
    work: scratch,
    app,
    source,
    signed: new Map(),
  };
  const tree = await signCopy(context);
  const derivative = json(await bind(context, tree, undefined));
  await writeDurably(path.join(scratch, "signed-derivative.json"), derivative);
  return { source, assertSource, record, app, tree, derivative };
}

/** The last look at signed bytes, right before they leave the scratch folder. */
async function lastLook({ app, tree, assertSource, alone }) {
  requireValue((await measureTree(app)).sha256 === tree, "SIGNED_APP_CHANGED");
  await assertSource();
  await alone();
}

/** Signs as `signIn` does, and stops before the notary. */
async function rehearseAlone(options) {
  const { work, output, alone } = options;
  const file = `${work}.notary.json`;
  const scratch = scratchOf(work);
  try {
    requireValue(!(await exists(output)), "SIGNED_OUTPUT_EXISTS");
    const { assertSource, app, tree, derivative } = await signUnsigned(
      { ...options, file, scratch },
      async () => {
        requireValue(!(await exists(file)), "REHEARSAL_BESIDE_SUBMISSION");
        return null;
      },
    );
    const result = path.join(scratch, "result");
    const signedApp = path.join(result, "Farol.app");
    await fs.mkdir(result, { mode: 0o700 });
    await fs.rename(app, signedApp);
    await writeDurably(path.join(result, "signed-derivative.json"), derivative);
    await fs.mkdir(path.dirname(output), { recursive: true });
    requireValue(
      same((await fs.readdir(result)).sort(), [
        "Farol.app",
        "signed-derivative.json",
      ]) &&
        (await fs.readFile(path.join(result, "signed-derivative.json"))).equals(
          Buffer.from(derivative, "utf8"),
        ),
      "SIGNED_APP_CHANGED",
    );
    await lastLook({ app: signedApp, tree, assertSource, alone });
    requireValue(!(await exists(output)), "SIGNED_OUTPUT_EXISTS");
    await fs.rename(result, output);
    return {
      rehearsal: true,
      signedTreeSha256: tree,
      path: path.join(output, "Farol.app"),
    };
  } finally {
    // Nothing of a rehearsal is sent, so all of its scratch folder is waste.
    await fs.rm(scratch, { recursive: true, force: true });
    await fs.rmdir(work).catch(() => undefined);
  }
}

async function signIn(options) {
  const { run, work, file, scratch, output, team, profile, alone, treeSha256 } =
    options;
  requireValue(!(await exists(output)), "SIGNED_OUTPUT_EXISTS");
  const signed = await signUnsigned(options, (source) =>
    readSubmission(file, { team, source: source.artifact.artifactSha256 }),
  );
  const { source, assertSource, tree: sealed } = signed;
  let { record } = signed;
  if (record === null)
    record = await submit({
      run,
      file,
      scratch,
      app: signed.app,
      profile,
      team,
      source: source.artifact.artifactSha256,
      tree: sealed,
      admit: () =>
        lastLook({ app: signed.app, tree: sealed, assertSource, alone }),
      // A run that lost its lock finds the record name free again once the
      // other run has published and removed its own.
      claimed: async () =>
        requireValue(!(await exists(output)), "SIGNED_OUTPUT_EXISTS"),
    });
  settle({ run, profile }, record);
  // These bytes are bound, and these bytes are published.
  const sent = path.join(work, record.scratch);
  const app = path.join(sent, "Farol.app");
  const derivative = await fs.readFile(
    path.join(sent, "signed-derivative.json"),
  );
  const declaration = JSON.parse(derivative.toString("utf8"));
  await bind(
    { run, app, source, team, treeSha256 },
    record.signedTreeSha256,
    declaration,
  );

  const result = path.join(scratch, "result");
  const signedApp = path.join(result, "Farol.app");
  await fs.mkdir(result, { mode: 0o700 });
  const tree = await staple(run, app, signedApp, record.signedTreeSha256);
  await bind(
    { run, app: signedApp, source, team, stapled: true, treeSha256 },
    tree,
    declaration,
  );
  const {
    electronSourceSha256: rawElectronTreeSha256,
    runtime: _raw,
    ...unsigned
  } = source.artifact;
  const artifact = {
    ...unsigned,
    schema: SIGNED_PACKAGE_SCHEMA,
    artifactPath: path.join(output, "Farol.app"),
    artifactSha256: tree,
    rawArtifactSha256: source.artifact.artifactSha256,
    rawElectronTreeSha256,
    runtime: signedRuntimeClosure(ELECTRON_RUNTIME, RUNTIME),
    signing: {
      kind: "developer-id",
      teamId: team,
      identifier: OUTER_COMPONENT.identifier,
      runtimeBytes: "signed-vendor-derivative",
      derivativeSha256: sha256(derivative),
      notarySubmissionId: record.submissionId,
    },
    notarized: true,
  };
  const documents = new Map([
    ["signed-derivative.json", derivative],
    ["artifact.json", Buffer.from(json(artifact), "utf8")],
  ]);
  for (const [name, bytes] of documents)
    await fs.writeFile(path.join(result, name), bytes, { mode: 0o600 });
  await fs.mkdir(path.dirname(output), { recursive: true });
  // One more look at all of it, and then the one step that makes it a signed
  // package.
  for (const [name, bytes] of documents)
    requireValue(
      (await fs.readFile(path.join(result, name))).equals(bytes),
      "SIGNED_APP_CHANGED",
    );
  requireValue(
    (await fs.readdir(result)).length === documents.size + 1 &&
      (await measureTree(signedApp)).sha256 === tree,
    "SIGNED_APP_CHANGED",
  );
  requireValue(!(await exists(output)), "SIGNED_OUTPUT_EXISTS");
  await alone();
  await fs.rename(result, output);
  await forgetSubmission(file, record);
  await fs.rm(sent, { recursive: true, force: true });
  return artifact;
}

async function main(arguments_) {
  const options = {};
  for (const argument of arguments_) {
    const [, valued, value, flag] =
      /^--(?:(identity|notary-profile)=(.+)|(rehearse))$/u.exec(argument) ?? [];
    const name = valued ?? flag;
    requireValue(
      name !== undefined && options[name] === undefined,
      "SIGNING_ARGUMENT_INVALID",
    );
    options[name] = value ?? true;
  }
  const { rehearse = false } = options;
  requireValue(
    rehearse !== (options["notary-profile"] !== undefined),
    "SIGNING_ARGUMENT_INVALID",
  );
  const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
  // Before anything is read: without the pinned team there is nothing to do.
  signingIdentity(options.identity, SIGNING_TEAM_ID);
  const { artifactFile } = candidatePaths(root);
  const candidate = await readJSON(artifactFile);
  assertCanonicalArtifactPath(root, candidate);
  const checkout = async () => sourceIdentity(root, ".");
  assertExactSourceIdentity(await checkout(), candidate);
  const verified = spawnSync(
    process.execPath,
    [path.join(root, "tooling/verify-package.mjs")],
    {
      cwd: root,
      stdio: "inherit",
      timeout: 15 * 60_000,
      killSignal: "SIGKILL",
    },
  );
  answered(
    { status: verified.status, failure: verified.error?.code },
    "verify-package",
    "source",
  );
  requireValue(verified.status === 0, "SIGNING_SOURCE_REFUSED");
  const artifact = await signPackage({
    source: path.dirname(artifactFile),
    work: path.join(root, "_output/signing"),
    output: path.join(
      root,
      rehearse ? "_output/signing-rehearsal" : "_output/signed",
    ),
    candidate: {
      artifactSha256: candidate.artifactSha256,
      buildId: candidate.buildId,
    },
    checkout,
    identity: options.identity,
    notaryProfile: options["notary-profile"],
    rehearse,
    run: toolRunner(),
  });
  process.stdout.write(json(artifact));
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
)
  try {
    await main(process.argv.slice(2));
  } catch (error) {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  }
