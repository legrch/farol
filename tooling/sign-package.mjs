import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { TREE_DIGEST_VERSION, treeDigest } from "./artifact-digest.mjs";
import { assertBuildIdentity } from "./build-identity-contract.mjs";
import { requireTool, verifiedSignature } from "./code-signature.mjs";
import { verifyGoCoreArtifact } from "./go-core-artifact.mjs";
import { isDeclaredLauncher } from "./native-launcher.mjs";
import { ELECTRON_RUNTIME } from "./runtime-contract.mjs";
import {
  SIGNED_DERIVATIVE_SCHEMA,
  assertSignedDerivativeBinding,
} from "./signed-derivative-contract.mjs";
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

// The signing stage: an unsigned package becomes a signed, notarized and
// stapled one. The order and its reasons are in
// docs/reference/modules/release/signed-package.md. Every external tool is
// called through `run`, and only the last step gives the result its name.
export const SIGNED_PACKAGE_SCHEMA = 8;
const NOTARY_SCHEMA = "farol.notary-submission/1";
const PROGRAMS = ["farol-backend", "update-archive.py", "tunnel-client"];
const TICKET = "Contents/CodeResources";

const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");
const json = (value) => `${JSON.stringify(value, null, 2)}\n`;
const readJSON = async (file) => JSON.parse(await fs.readFile(file, "utf8"));
const same = (left, right) => JSON.stringify(left) === JSON.stringify(right);
const byPath = (left, right) => (left.path < right.path ? -1 : 1);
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
const copyApp = (from, to) =>
  fs.cp(from, to, {
    recursive: true,
    verbatimSymlinks: true,
    preserveTimestamps: true,
  });
async function measureFile(file) {
  const bytes = await fs.readFile(file);
  return { kind: "file", size: bytes.length, sha256: sha256(bytes) };
}
async function measureTree(directory) {
  return {
    kind: "tree",
    version: TREE_DIGEST_VERSION,
    sha256: await treeDigest(directory),
  };
}
async function measure(target) {
  return (await fs.lstat(target)).isDirectory()
    ? measureTree(target)
    : measureFile(target);
}

/** Every program in the app has to be in the policy, and the policy in the app. */
async function assertInventory(app) {
  const found = [];
  async function visit(directory) {
    for (const entry of await fs.readdir(directory, { withFileTypes: true })) {
      const target = path.join(directory, entry.name);
      if (entry.isDirectory()) await visit(target);
      else if (entry.isFile()) {
        const handle = await fs.open(target, "r");
        const head = Buffer.alloc(4);
        await handle.read(head, 0, 4, 0);
        await handle.close();
        if (
          ["cffaedfe", "cefaedfe", "cafebabe", "cafebabf"].includes(
            head.toString("hex"),
          )
        )
          found.push(path.relative(app, target));
      }
    }
  }
  await visit(app);
  const listed = [...INNER_COMPONENTS, OUTER_COMPONENT].map(
    (component) => component.executable,
  );
  const unlisted = found.filter((name) => !listed.includes(name));
  const missing = listed.filter((name) => !found.includes(name));
  requireValue(
    unlisted.length === 0,
    `SIGNING_PROGRAM_UNLISTED:${unlisted.join(",")}`,
  );
  requireValue(
    missing.length === 0,
    `SIGNING_PROGRAM_MISSING:${missing.join(",")}`,
  );
}

async function assertManifestTrue(app, manifest) {
  const resources = path.join(app, RESOURCES);
  for (const entry of manifest.entries)
    requireValue(
      sha256(await fs.readFile(path.join(resources, entry))) ===
        manifest.entrySha256[entry],
      `SIGNING_ENTRY_DIGEST_FALSE:${entry}`,
    );
}

/** The unsigned package, proven against the pins that signing makes unreadable. */
async function readUnsigned(directory, vendor) {
  const app = path.join(directory, "Farol.app");
  const artifact = await readJSON(path.join(directory, "artifact.json"));
  requireValue(
    artifact.schema === 7 &&
      artifact.signing?.kind === "unsigned" &&
      artifact.notarized === false &&
      artifact.sourceDirty === false,
    "SIGNING_SOURCE_NOT_UNSIGNED",
  );
  requireValue(
    (await treeDigest(app)) === artifact.artifactSha256,
    "SIGNING_SOURCE_DIGEST_MISMATCH",
  );
  const resources = path.join(app, RESOURCES);
  const manifestFile = path.join(resources, "build-manifest.json");
  const manifest = await readJSON(manifestFile);
  const identity = assertBuildIdentity(
    await readJSON(path.join(resources, "build-identity.json")),
  );
  requireValue(
    manifest.schema === 4 &&
      manifest.buildId === identity.buildId &&
      artifact.buildId === identity.buildId &&
      artifact.version === identity.version &&
      artifact.buildVersion === identity.buildVersion,
    "SIGNING_SOURCE_BUILD_MISMATCH",
  );
  assertAboveLastUnsigned(identity);
  const launcher = await fs.readFile(path.join(app, LAUNCHER));
  requireValue(
    manifest.launcher !== undefined &&
      isDeclaredLauncher(launcher, manifest.launcher),
    "SIGNING_NATIVE_LAUNCHER_REQUIRED",
  );
  await verifyGoCoreArtifact(resources, manifest.core, identity);
  await assertManifestTrue(app, manifest);
  requireValue(
    (await treeDigest(path.join(app, RUNTIME))) === vendor.runtimeTree,
    "SIGNING_VENDOR_RUNTIME_MISMATCH",
  );
  for (const name of ["tunnel-client", "update-archive.py"])
    requireValue(
      sha256(await fs.readFile(path.join(resources, name))) === vendor[name],
      `SIGNING_VENDOR_BYTES_MISMATCH:${name}`,
    );
  await assertInventory(app);
  const components = [];
  for (const component of [...INNER_COMPONENTS, OUTER_COMPONENT])
    components.push({
      path: component.path,
      role: component.role,
      raw: await measure(path.join(app, component.path)),
    });
  return {
    app,
    artifact,
    manifest,
    identity,
    raw: {
      buildIdentity: identity,
      buildManifestSha256: sha256(await fs.readFile(manifestFile)),
      inputLedgerSha256: manifest.inputLedgerSha256,
      runtime: {
        version: ELECTRON_RUNTIME.version,
        platform: ELECTRON_RUNTIME.platform,
        arch: ELECTRON_RUNTIME.arch,
        distributionAsset: ELECTRON_RUNTIME.distribution.asset,
        distributionSha256: ELECTRON_RUNTIME.distribution.sha256,
        extractedTree: await measureTree(path.join(app, RUNTIME)),
      },
      components: components.sort(byPath),
    },
  };
}

/**
 * main.cjs has the size and digest of every program compiled in. Exactly these
 * change to the signed ones; undoing it has to give the bytes of the build.
 */
export function rewriteHostDeclarations(text, changes) {
  const substitute = (input, from, to) => {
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

/** The manifests inside the app, after its programs and before its seal. */
async function writeInnerManifests(app, source) {
  const resources = path.join(app, RESOURCES);
  const at = (name) => path.join(resources, name);
  const changes = [];
  for (const name of PROGRAMS)
    changes.push({
      raw: await measureFile(path.join(source.app, RESOURCES, name)),
      signed: await measureFile(at(name)),
    });
  const { size, sha256: backend } = changes[0].signed;
  const core = {
    ...source.manifest.core,
    binary: { ...source.manifest.core.binary, size, sha256: backend },
  };
  const rawCore = await measureFile(at("core-artifact.json"));
  await fs.writeFile(at("core-artifact.json"), json(core));
  await verifyGoCoreArtifact(resources, core, source.identity);
  changes.push({
    raw: rawCore,
    signed: await measureFile(at("core-artifact.json")),
  });
  await fs.writeFile(
    at("main.cjs"),
    rewriteHostDeclarations(await fs.readFile(at("main.cjs"), "utf8"), changes),
  );
  const entrySha256 = { ...source.manifest.entrySha256 };
  for (const name of [...PROGRAMS, "core-artifact.json", "main.cjs"]) {
    requireValue(
      Object.hasOwn(entrySha256, name),
      `SIGNING_ENTRY_UNDECLARED:${name}`,
    );
    entrySha256[name] = sha256(await fs.readFile(at(name)));
  }
  await fs.writeFile(
    at("build-manifest.json"),
    json({ ...source.manifest, core, entrySha256 }),
  );
}

async function sign(run, app, work, component, { identity, team }) {
  const outer = component === OUTER_COMPONENT;
  const target = outer ? app : path.join(app, component.path);
  const { mode } = await fs.lstat(target);
  const expected = expectedSignature(component, team);
  const entitlements = path.join(work, "entitlements.plist");
  if (component.entitlements.length > 0)
    await fs.writeFile(entitlements, entitlementsPlist(component.entitlements));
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
      component.identifier,
      `-r=designated => ${expected.designatedRequirement}`,
      ...(component.entitlements.length > 0
        ? ["--entitlements", entitlements]
        : []),
      target,
    ],
    `SIGNING_FAILED:${component.path}`,
  );
  await fs.chmod(target, mode & 0o777);
  verifiedSignature(run, target, expected);
}

/**
 * Reads the signed app again, from its bytes and its signatures alone. Every
 * hash in it has to be true, and every signature the one of the policy.
 */
async function observe(run, app, team) {
  await assertInventory(app);
  const manifest = await readJSON(
    path.join(app, RESOURCES, "build-manifest.json"),
  );
  await assertManifestTrue(app, manifest);
  await verifyGoCoreArtifact(
    path.join(app, RESOURCES),
    manifest.core,
    assertBuildIdentity(
      await readJSON(path.join(app, RESOURCES, "build-identity.json")),
    ),
  );
  const outerSignature = verifiedSignature(
    run,
    app,
    expectedSignature(OUTER_COMPONENT, team),
  );
  const components = [];
  for (const component of [...INNER_COMPONENTS, OUTER_COMPONENT]) {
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
  return {
    appTree: await measureTree(app),
    components: components.sort(byPath),
    outerSignature,
  };
}

/** Raw bytes, policy and what macOS sees now, held against one declaration. */
async function bind(run, app, source, team, declaration) {
  const observed = await observe(run, app, team);
  return assertSignedDerivativeBinding(
    declaration ?? {
      schema: SIGNED_DERIVATIVE_SCHEMA,
      stage: "signed-pre-notarization",
      raw: source.raw,
      signed: observed,
    },
    {
      trustedRaw: source.raw,
      signaturePolicy: {
        outer: expectedSignature(OUTER_COMPONENT, team),
        components: [...INNER_COMPONENTS, OUTER_COMPONENT]
          .map((component) => ({
            path: component.path,
            signature: expectedSignature(component, team),
          }))
          .sort(byPath),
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

async function writeDurably(file, value) {
  const handle = await fs.open(`${file}.next`, "w", 0o600);
  try {
    await handle.writeFile(json(value));
    await handle.sync();
  } finally {
    await handle.close();
  }
  await fs.rename(`${file}.next`, file);
  const directory = await fs.open(path.dirname(file), "r");
  try {
    await directory.sync();
  } finally {
    await directory.close();
  }
}

function notaryAnswer(answer) {
  try {
    const value = JSON.parse(answer.stdout);
    return value !== null && typeof value === "object" ? value : {};
  } catch {
    return {};
  }
}

/**
 * One submission in the life of a package. The record says `submitting` before
 * the submission leaves, so a lost answer stays unknown and is never sent again.
 */
async function submit({ run, work, app, source, team, profile }) {
  const file = path.join(work, "notary.json");
  const archive = path.join(work, "notary.zip");
  requireTool(
    run,
    "ditto",
    ["-c", "-k", "--keepParent", app, archive],
    "SIGNING_ARCHIVE_FAILED",
  );
  const record = {
    schema: NOTARY_SCHEMA,
    state: "submitting",
    submissionId: null,
    team,
    sourceArtifactSha256: source.artifact.artifactSha256,
    signedTreeSha256: await treeDigest(app),
    archiveSha256: (await measureFile(archive)).sha256,
  };
  await writeDurably(file, record);
  const answer = run("notarytool", [
    "submit",
    archive,
    "--keychain-profile",
    profile,
    "--output-format",
    "json",
    "--no-wait",
  ]);
  const { id } = notaryAnswer(answer);
  if (answer?.status !== 0 || !/^[0-9a-f-]{36}$/iu.test(id ?? ""))
    throw new Error("NOTARY_SUBMISSION_UNKNOWN");
  const submitted = { ...record, state: "submitted", submissionId: id };
  await writeDurably(file, submitted);
  // Only a wait: what it says is asked again below.
  run("notarytool", [
    "wait",
    id,
    "--keychain-profile",
    profile,
    "--timeout",
    "30m",
  ]);
  return submitted;
}

function settle({ run, profile }, record) {
  requireValue(record.state === "submitted", "NOTARY_SUBMISSION_UNKNOWN");
  const answer = run("notarytool", [
    "info",
    record.submissionId,
    "--keychain-profile",
    profile,
    "--output-format",
    "json",
  ]);
  const { id, status } = notaryAnswer(answer);
  if (answer?.status !== 0 || id !== record.submissionId)
    throw new Error("NOTARY_STATUS_UNKNOWN");
  if (status === "In Progress") throw new Error("NOTARY_PENDING");
  if (status !== "Accepted") throw new Error(`NOTARY_REFUSED:${status}`);
}

/** Staples a copy, and proves that the ticket is all that was added. */
async function staple(run, app, stapled, signedTree) {
  await fs.rm(stapled, { recursive: true, force: true });
  await copyApp(app, stapled);
  requireTool(run, "stapler", ["staple", stapled], "STAPLE_FAILED");
  requireTool(run, "stapler", ["validate", stapled], "STAPLE_INVALID");
  const ticket = path.join(stapled, TICKET);
  requireValue(await exists(ticket), "STAPLE_TICKET_MISSING");
  const aside = `${stapled}.ticket`;
  await fs.rename(ticket, aside);
  const without = await treeDigest(stapled);
  await fs.rename(aside, ticket);
  requireValue(without === signedTree, "STAPLE_CHANGED_THE_APP");
}

const VENDOR = async () => ({
  runtimeTree: ELECTRON_RUNTIME.extractedTreeDigest,
  "tunnel-client": (await import("../apps/desktop/tunnel-client-contract.ts"))
    .TUNNEL_CLIENT.sha256,
  "update-archive.py": (await import("./native-archive-build.mjs"))
    .NATIVE_ARCHIVE_SHA256,
});

/**
 * Makes `output` from the unsigned package in `source`. `work` keeps an
 * unfinished run; after a submission a new call goes on with that one.
 */
export async function signPackage({
  source: directory,
  work,
  output,
  identity,
  notaryProfile: profile,
  run,
  team = SIGNING_TEAM_ID,
  vendor,
}) {
  pinnedTeam(team);
  signingIdentity(identity, team);
  requireValue(
    /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/u.test(profile ?? ""),
    "NOTARY_PROFILE_INVALID",
  );
  requireValue(!(await exists(output)), "SIGNED_OUTPUT_EXISTS");
  const source = await readUnsigned(directory, vendor ?? (await VENDOR()));
  const app = path.join(work, "Farol.app");
  const declarationFile = path.join(work, "signed-derivative.json");
  const context = { run, work, app, source, team, profile };
  let record;
  if (await exists(path.join(work, "notary.json"))) {
    record = await readJSON(path.join(work, "notary.json"));
    requireValue(
      record.schema === NOTARY_SCHEMA &&
        record.team === team &&
        record.sourceArtifactSha256 === source.artifact.artifactSha256,
      "NOTARY_RECORD_OF_ANOTHER_PACKAGE",
    );
  } else {
    // Nothing left this Mac yet, so an unfinished attempt is only waste.
    await fs.rm(work, { recursive: true, force: true });
    await fs.mkdir(work, { recursive: true, mode: 0o700 });
    await copyApp(source.app, app);
    requireValue(
      (await treeDigest(app)) === source.artifact.artifactSha256,
      "SIGNING_COPY_MISMATCH",
    );
    for (const component of INNER_COMPONENTS)
      await sign(run, app, work, component, { identity, team });
    await writeInnerManifests(app, source);
    await sign(run, app, work, OUTER_COMPONENT, { identity, team });
    await writeDurably(
      declarationFile,
      await bind(run, app, source, team, undefined),
    );
    record = await submit(context);
  }
  settle(context, record);
  const declaration = await readJSON(declarationFile);
  await bind(run, app, source, team, declaration);
  requireValue(
    declaration.signed.appTree.sha256 === record.signedTreeSha256,
    "NOTARY_RECORD_OF_ANOTHER_PACKAGE",
  );

  const result = path.join(work, "result");
  const signedApp = path.join(result, "Farol.app");
  await fs.rm(result, { recursive: true, force: true });
  await fs.mkdir(result, { mode: 0o700 });
  await staple(run, app, signedApp, record.signedTreeSha256);
  const after = await observe(run, signedApp, team);
  requireValue(
    same(after.components, declaration.signed.components) &&
      same(after.outerSignature, declaration.signed.outerSignature),
    "SIGNED_APP_CHANGED",
  );
  const derivative = await fs.readFile(declarationFile);
  const artifact = {
    ...source.artifact,
    schema: SIGNED_PACKAGE_SCHEMA,
    artifactPath: path.join(output, "Farol.app"),
    artifactSha256: after.appTree.sha256,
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
  await fs.writeFile(path.join(result, "signed-derivative.json"), derivative, {
    mode: 0o600,
  });
  await fs.writeFile(path.join(result, "artifact.json"), json(artifact), {
    mode: 0o600,
  });
  await fs.mkdir(path.dirname(output), { recursive: true });
  // The one step that makes it a signed package.
  await fs.rename(result, output);
  await fs.rm(work, { recursive: true, force: true });
  return artifact;
}

function macTool(tool, arguments_) {
  const [command, prefix] = {
    codesign: ["/usr/bin/codesign", []],
    ditto: ["/usr/bin/ditto", []],
    notarytool: ["/usr/bin/xcrun", ["notarytool"]],
    stapler: ["/usr/bin/xcrun", ["stapler"]],
  }[tool];
  return spawnSync(command, [...prefix, ...arguments_], {
    encoding: "utf8",
    maxBuffer: 4 * 1024 * 1024,
  });
}

async function main(arguments_) {
  const options = {};
  for (const argument of arguments_) {
    const [, name, value] =
      /^--(identity|notary-profile)=(.+)$/u.exec(argument) ?? [];
    requireValue(
      name !== undefined && options[name] === undefined,
      "SIGNING_ARGUMENT_INVALID",
    );
    options[name] = value;
  }
  const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
  // Before anything is read: without the pinned team there is nothing to do.
  signingIdentity(options.identity, SIGNING_TEAM_ID);
  const verified = spawnSync(
    process.execPath,
    [path.join(root, "tooling/verify-package.mjs")],
    { cwd: root, stdio: "inherit" },
  );
  requireValue(verified.status === 0, "SIGNING_SOURCE_REFUSED");
  const artifact = await signPackage({
    source: path.join(root, "_output/package"),
    work: path.join(root, "_output/signing"),
    output: path.join(root, "_output/signed"),
    identity: options.identity,
    notaryProfile: options["notary-profile"],
    run: macTool,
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
