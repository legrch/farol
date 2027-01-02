// The four files of a signed release, made by the producers: the signing stage
// over a synthetic package with scripted Apple tools, the ZIP writer of
// prepare-release-archive.py and the feed tool. Nothing here is a real program,
// signature or update key. The caller stands in for PlistBuddy.
import { execFileSync } from "node:child_process";
import { generateKeyPairSync } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { appcast } from "../../tooling/appcast.mjs";
import {
  TREE_DIGEST_VERSION,
  treeDigest,
} from "../../tooling/artifact-digest.mjs";
import { packageInfoPlist } from "../../tooling/package-platform.mjs";
import { signPackage } from "../../tooling/sign-package.mjs";
import {
  LAUNCHER,
  LAST_UNSIGNED_RELEASE,
  RESOURCES,
  SIGNING_TEAM_ID,
} from "../../tooling/signing-policy.mjs";
import { frameworkPath } from "../../tooling/sparkle-package.mjs";
import { scriptedSigner } from "./scripted-signer.mjs";
import {
  program,
  putFile,
  sealPackage,
  writePrograms,
} from "./unsigned-package.mjs";

const [major, minor, patch] = LAST_UNSIGNED_RELEASE.version.split(".");
export const VERSION = `${major}.${minor}.${Number(patch) + 1}`;
const BUILD = String(Number(LAST_UNSIGNED_RELEASE.buildVersion) + 1);
const producer = fileURLToPath(
  new URL("../../tooling/prepare-release-archive.py", import.meta.url),
);

// The archive, its manifest and checksums, with the producer's own entry walk,
// member writer and identity fields.
const archiveCode = `
import hashlib, importlib.util, json, pathlib, stat, sys, zipfile
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location('producer', sys.argv[1])
producer = importlib.util.module_from_spec(spec)
spec.loader.exec_module(producer)
package, destination = map(pathlib.Path, sys.argv[2:])
producer.PACKAGE, producer.APP = package, package / producer.APP_NAME
artifact = json.loads((package / 'artifact.json').read_text())
public = dict(artifact, artifactPath=producer.APP_NAME)
name = f"Farol-{artifact['version']}-darwin-arm64.zip"
with zipfile.ZipFile(destination / name, 'x', allowZip64=False) as archive:
    for path, member, info in producer.members():
        producer.add_member(archive, path, member, info)
    member = zipfile.ZipInfo('artifact.json')
    member.create_system = 3
    member.external_attr = (stat.S_IFREG | 0o644) << 16
    archive.writestr(member, json.dumps(public, indent=2) + '\\n')
data = (destination / name).read_bytes()
digest = hashlib.sha256(data).hexdigest()
manifest = {field: artifact[field] for field in producer.FIELDS}
manifest.update(schema='farol.github-release/2', repository='legrch/farol', channel='stable',
                archiveSha256=digest, archiveName=name, archiveSize=len(data), platform='darwin',
                arch='arm64', signing=artifact['signing']['kind'], notarized=artifact['notarized'],
                sourceDirty=False, teamId=artifact['signing']['teamId'])
(destination / 'farol-release.json').write_text(json.dumps(manifest, indent=2) + '\\n')
(destination / 'SHA256SUMS').write_text(f'{digest}  {name}\\n')
`;

/** Signs one package under `root`, with a launcher of the given size. */
export async function signedPackage(root, { launcherSize } = {}) {
  const source = path.join(root, "package");
  const app = path.join(source, "Farol.app");
  const output = path.join(root, "signed");
  const { publicKey, privateKey } = generateKeyPairSync("ed25519");
  const updates = {
    feedUrl: "https://example.test/updates.xml",
    publicEdKey: Buffer.from(
      publicKey.export({ format: "jwk" }).x,
      "base64url",
    ).toString("base64"),
  };
  await writePrograms(app, updates);
  await putFile(app, LAUNCHER, program(LAUNCHER, launcherSize), 0o755);
  await putFile(
    app,
    "Contents/Info.plist",
    packageInfoPlist({
      updates,
      runtimePlist: "stood-in",
      bundleVersion: VERSION,
      buildVersion: BUILD,
    }),
  );
  // The links that Sparkle.framework has.
  const framework = path.join(app, frameworkPath);
  await fs.symlink("B", path.join(framework, "Versions/Current"));
  for (const name of ["Sparkle", "Autoupdate", "Updater.app"])
    await fs.symlink(`Versions/Current/${name}`, path.join(framework, name));
  const treeSha256 = await treeDigest(framework);
  const names = ["version", "builtAt", "sourceCommit", "sourceTreeDigest"];
  const pick = (identity) =>
    Object.fromEntries(
      ["product", "bundleId", ...names].map((name) => [name, identity[name]]),
    );
  const { identity, vendor, candidate, checkout } = await sealPackage({
    source,
    feed: updates,
    treeSha256,
    version: VERSION,
    buildVersion: BUILD,
    change: {
      manifest: (identity) => ({
        ...pick(identity),
        sourceMode: "head-exact",
        inputExact: true,
        dirty: false,
      }),
      artifact: (identity) => ({
        ...pick(identity),
        treeDigestVersion: TREE_DIGEST_VERSION,
        updateChannel: identity.updateChannel,
      }),
    },
  });
  await signPackage({
    source,
    work: path.join(root, "signing"),
    output,
    identity: `Developer ID Application: Nobody (${SIGNING_TEAM_ID})`,
    notaryProfile: "farol-notary",
    treeSha256,
    updates,
    vendor,
    candidate,
    checkout: async () => checkout,
    run: scriptedSigner().run,
  });
  return { output, updates, privateKey, head: identity.sourceCommit };
}

/**
 * Publishes a signed package into the new directory `destination`. `alter`
 * changes its build manifest first, and the artifact digest follows the change.
 */
export async function producedRelease(signed, destination, alter) {
  const { output, updates, privateKey } = signed;
  const package_ = `${destination}.package`;
  await fs.cp(output, package_, { recursive: true, verbatimSymlinks: true });
  const artifactFile = path.join(package_, "artifact.json");
  const artifact = JSON.parse(await fs.readFile(artifactFile, "utf8"));
  if (alter) {
    const app = path.join(package_, "Farol.app");
    const file = path.join(app, RESOURCES, "build-manifest.json");
    const manifest = JSON.parse(await fs.readFile(file, "utf8"));
    alter(manifest);
    await fs.writeFile(file, JSON.stringify(manifest));
    artifact.artifactSha256 = await treeDigest(app);
    await fs.writeFile(artifactFile, JSON.stringify(artifact));
  }
  await fs.mkdir(destination);
  execFileSync("/usr/bin/python3", [
    "-I",
    "-c",
    archiveCode,
    producer,
    package_,
    destination,
  ]);
  const key = `${destination}.pem`;
  await fs.writeFile(key, privateKey.export({ format: "pem", type: "pkcs8" }), {
    mode: 0o600,
  });
  appcast(
    [
      "make",
      "--release=" + destination,
      "--previous=none",
      "--key=" + key,
      "--out=" + path.join(destination, "appcast.xml"),
    ],
    { updates },
  );
  return destination;
}
