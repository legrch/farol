import { execFileSync, spawnSync } from "node:child_process";
import {
  createHash,
  createPrivateKey,
  createPublicKey,
  verify,
} from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { parseArgs } from "node:util";
import { assertBuildIdentity } from "./build-identity-contract.mjs";
import { productBundleName, productName } from "./harness-identity.ts";
import { RELEASE_TAG } from "./release-identity.mjs";
import {
  assertAboveLastUnsigned,
  BUNDLE_ID,
  RESOURCES,
} from "./signing-policy.mjs";
import { signArchive, signFeed, verifyFeed } from "./sparkle-signature.mjs";
import {
  archiveName,
  feedLimit,
  pinnedUpdates,
  regular,
  releaseRepository,
  signedRelease,
} from "./release-assets.mjs";

function requireValue(ok, code) {
  if (!ok) throw new Error(code);
}

const systemVersion =
  /^[1-9][0-9]*\.(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*))?$/u;

// Sparkle keeps an Ed25519 key in the login keychain as the base64 of its
// 32-byte seed. The prefix makes that seed a PKCS#8 key.
const pkcs8Prefix = Buffer.from("302e020100300506032b657004220420", "hex");
const keychainError = "APPCAST_KEYCHAIN_KEY_INVALID";

export function keychainKey(output) {
  const value = /^([A-Za-z0-9+/]{43}=)\n?$/u.exec(output)?.[1];
  const seed = Buffer.from(value ?? "", "base64");
  requireValue(
    seed.length === 32 && seed.toString("base64") === value,
    keychainError,
  );
  return createPrivateKey({
    key: Buffer.concat([pkcs8Prefix, seed]),
    format: "der",
    type: "pkcs8",
  });
}

// The login keychain is named: another one in the search list may hold an item of
// the same name.
export const keychainArguments = (home) => [
  "find-generic-password",
  "-s",
  "https://sparkle-project.org",
  "-a",
  "farol",
  "-w",
  path.join(home, "Library", "Keychains", "login.keychain-db"),
];

// macOS may ask the owner to allow the read. The value stays in memory.
function keychain() {
  const home = os.homedir();
  const { status, error, stdout } = spawnSync(
    "/usr/bin/security",
    keychainArguments(home),
    {
      encoding: "utf8",
      env: { HOME: home, PATH: "/usr/bin:/bin" },
      stdio: ["ignore", "pipe", "ignore"],
      timeout: 120_000,
      killSignal: "SIGKILL",
      maxBuffer: 4096,
    },
  );
  requireValue(!error && status === 0, keychainError);
  return keychainKey(stdout);
}

function privateKey(file) {
  const { O_RDONLY, O_NOFOLLOW, O_NONBLOCK } = fs.constants;
  let fd;
  try {
    fd = fs.openSync(file, O_RDONLY | O_NOFOLLOW | O_NONBLOCK);
    const info = fs.fstatSync(fd);
    requireValue(
      info.isFile() &&
        info.uid === process.getuid() &&
        !(info.mode & 0o077) &&
        info.size <= 4096,
      "APPCAST_KEY_FILE_INVALID",
    );
    const pem = fs.readFileSync(fd, "utf8");
    const match =
      /^-----BEGIN PRIVATE KEY-----\r?\n([A-Za-z0-9+/=\r\n]+)\r?\n-----END PRIVATE KEY-----(?:\r?\n)?$/u.exec(
        pem,
      );
    if (!match) throw new Error();
    const der = Buffer.from(match[1], "base64");
    const key = createPrivateKey({ key: der, format: "der", type: "pkcs8" });
    if (
      key.asymmetricKeyType !== "ed25519" ||
      der.toString("base64") !== match[1].replace(/[\r\n]/gu, "") ||
      !key.export({ format: "der", type: "pkcs8" }).equals(der)
    )
      throw new Error();
    return key;
  } catch {
    throw new Error("APPCAST_KEY_FILE_INVALID");
  } finally {
    if (fd !== undefined) fs.closeSync(fd);
  }
}

function publicKey(base64) {
  const raw = Buffer.from(base64, "base64");
  requireValue(
    raw.length === 32 && raw.toString("base64") === base64,
    "APPCAST_PUBLIC_KEY_INVALID",
  );
  return createPublicKey({
    format: "jwk",
    key: { kty: "OKP", crv: "Ed25519", x: raw.toString("base64url") },
  });
}

// Read the same snapshot used for the digest and signature. Python's standard
// library understands the producer's ZIP and plist formats without extraction.
function packageUpdates(bytes, release) {
  let metadata;
  try {
    const output = execFileSync(
      "/usr/bin/python3",
      [
        "-I",
        "-c",
        `
import io, json, plistlib, sys, zipfile
with zipfile.ZipFile(io.BytesIO(sys.stdin.buffer.read())) as archive:
    def read(name, limit):
        entries = [item for item in archive.infolist() if item.filename == name]
        if len(entries) != 1 or entries[0].file_size > limit:
            raise ValueError()
        return archive.read(entries[0])
    build = json.loads(read(sys.argv[1], 16 * 1024 * 1024))
    info = plistlib.loads(read(sys.argv[2], 1024 * 1024))
    identity = json.loads(read(sys.argv[3], 8192))
    artifact = json.loads(read("artifact.json", 16384))
    print(json.dumps(dict(artifact=artifact, identity=identity, updates=build["updates"],
                          manifest=dict(buildId=build["buildId"], version=build["version"], bundleId=build["bundleId"]),
                          publicEdKey=info["SUPublicEDKey"], feedUrl=info["SUFeedURL"],
                          minimum=info["LSMinimumSystemVersion"], identifier=info["CFBundleIdentifier"],
                          short=info["CFBundleShortVersionString"], build=info["CFBundleVersion"])))
`,
        `${productBundleName}/${RESOURCES}/build-manifest.json`,
        `${productBundleName}/Contents/Info.plist`,
        `${productBundleName}/${RESOURCES}/build-identity.json`,
      ],
      { input: bytes, stdio: ["pipe", "pipe", "ignore"], maxBuffer: 65536 },
    );
    metadata = JSON.parse(output);
    assertBuildIdentity(metadata.identity);
  } catch {
    throw new Error("APPCAST_PACKAGE_INVALID");
  }
  const {
    artifact,
    identity,
    manifest,
    updates,
    publicEdKey,
    feedUrl,
    minimum,
    identifier,
    short,
    build,
  } = metadata;
  requireValue(
    artifact?.schema === 8 &&
      artifact.signing?.kind === release.signing &&
      artifact.signing.teamId === release.teamId &&
      artifact.signing.identifier === BUNDLE_ID &&
      artifact.notarized === true &&
      [
        "bundleId",
        "version",
        "buildVersion",
        "sourceCommit",
        "buildId",
        "artifactSha256",
      ].every((name) => artifact[name] === release[name]),
    "APPCAST_SIGNED_PACKAGE_REQUIRED",
  );
  requireValue(
    ["buildId", "version", "bundleId"].every(
      (name) =>
        manifest[name] === release[name] && identity[name] === release[name],
    ) &&
      ["buildVersion", "sourceCommit", "sourceTreeDigest", "sourceDirty"].every(
        (name) => identity[name] === release[name],
      ) &&
      identity.updateChannel === "github-stable" &&
      identifier === BUNDLE_ID &&
      short === release.version &&
      build === release.buildVersion &&
      typeof feedUrl === "string" &&
      typeof publicEdKey === "string" &&
      // Sparkle reads the plist; the manifest only declares the same settings.
      updates.feedUrl === feedUrl &&
      updates.publicEdKey === publicEdKey &&
      typeof minimum === "string" &&
      systemVersion.test(minimum),
    "APPCAST_PACKAGE_INVALID",
  );
  return { publicEdKey, feedUrl, minimum };
}

function validateVersion({ version, buildVersion }) {
  requireValue(
    typeof version === "string" &&
      RELEASE_TAG.test(`v${version}`) &&
      version
        .split(".")
        .every(
          (part) =>
            /^\d{1,20}$/u.test(part) && BigInt(part) <= 18446744073709551615n,
        ) &&
      typeof buildVersion === "string" &&
      /^[1-9][0-9]{0,8}$/u.test(buildVersion),
    "APPCAST_VERSION_INVALID",
  );
  assertAboveLastUnsigned({ version, buildVersion });
}

// The claims of a manifest, before anything that it names is used.
function judgeManifest(release, team) {
  requireValue(
    release && signedRelease(release, team),
    "APPCAST_SIGNED_RELEASE_REQUIRED",
  );
  validateVersion(release);
  const { version, buildVersion } = release;
  requireValue(
    release.repository === releaseRepository &&
      release.bundleId === BUNDLE_ID &&
      release.product === productName &&
      release.channel === "stable" &&
      release.platform === "darwin" &&
      release.arch === "arm64" &&
      release.sourceDirty === false &&
      typeof release.sourceCommit === "string" &&
      /^[a-f0-9]{40}$/u.test(release.sourceCommit) &&
      release.archiveName === archiveName(version) &&
      ["buildId", "artifactSha256", "sourceTreeDigest", "archiveSha256"].every(
        (name) =>
          typeof release[name] === "string" &&
          /^[a-f0-9]{64}$/u.test(release[name]),
      ),
    "APPCAST_RELEASE_INVALID",
  );
}

// These bytes against a judged manifest.
function judgeArchive(release, bytes) {
  const { version, buildVersion } = release;
  requireValue(
    bytes.length === release.archiveSize &&
      createHash("sha256").update(bytes).digest("hex") ===
        release.archiveSha256,
    "APPCAST_ARCHIVE_DIGEST_INVALID",
  );
  const { publicEdKey, feedUrl, minimum } = packageUpdates(bytes, release);
  return { version, buildVersion, minimum, feedUrl, publicEdKey, bytes };
}

function readRelease(directory, team) {
  const file = path.join(directory, "farol-release.json");
  regular(file, 16384);
  const release = JSON.parse(fs.readFileSync(file, "utf8"));
  judgeManifest(release, team);
  const archive = path.join(directory, release.archiveName);
  const info = regular(archive, 2147483648);
  requireValue(
    info.size === release.archiveSize,
    "APPCAST_ARCHIVE_SIZE_INVALID",
  );
  return judgeArchive(release, fs.readFileSync(archive));
}

function requirePackageKey(release, key) {
  const raw = Buffer.from(key.export({ format: "jwk" }).x, "base64url");
  requireValue(
    raw.toString("base64") === release.publicEdKey,
    "APPCAST_PACKAGE_KEY_MISMATCH",
  );
}

// Installed copies ask one address and take one key, and no later feed can
// reach a copy that was released with others.
function requirePinnedUpdates(release, updates) {
  requireValue(
    release.publicEdKey === updates.publicEdKey,
    "APPCAST_PACKAGE_KEY_MISMATCH",
  );
  requireValue(
    release.feedUrl === updates.feedUrl,
    "APPCAST_PACKAGE_FEED_MISMATCH",
  );
}

// Refuse an unusable output before the key is read. The write stays exclusive.
function newFile(file) {
  try {
    fs.accessSync(path.dirname(file), fs.constants.W_OK);
    requireValue(
      !file.endsWith(path.sep) &&
        fs.statSync(path.dirname(file)).isDirectory() &&
        !fs.lstatSync(file, { throwIfNoEntry: false }),
    );
  } catch {
    throw new Error("APPCAST_OUTPUT_INVALID");
  }
}

function xml({ version, buildVersion, minimum, length, signature }) {
  // All substitutions have closed alphabets (versions, decimal length, base64
  // and pinned identity). Escape the attribute value at the XML boundary.
  const url = `https://github.com/${releaseRepository}/releases/download/v${version}/${archiveName(version)}`;
  const escaped = url
    .replaceAll("&", "&amp;")
    .replaceAll('"', "&quot;")
    .replaceAll("<", "&lt;");
  return `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">
  <channel>
    <title>${productName}</title>
    <sparkle:bundleIdentifier>${BUNDLE_ID}</sparkle:bundleIdentifier>
    <item>
      <sparkle:version>${buildVersion}</sparkle:version>
      <sparkle:shortVersionString>${version}</sparkle:shortVersionString>
      <sparkle:minimumSystemVersion>${minimum}</sparkle:minimumSystemVersion>
      <sparkle:hardwareRequirements>arm64</sparkle:hardwareRequirements>
      <enclosure url="${escaped}" length="${length}" type="application/octet-stream" sparkle:edSignature="${signature}"/>
    </item>
  </channel>
</rss>
`;
}

function readFeed(text, key) {
  requireValue(verifyFeed(text, key), "APPCAST_SIGNATURE_INVALID");
  const field = (pattern) => pattern.exec(text)?.[1];
  const item = {
    version: field(/<sparkle:shortVersionString>([0-9.]+)</u),
    buildVersion: field(/<sparkle:version>([0-9]+)</u),
    minimum: field(/<sparkle:minimumSystemVersion>([0-9.]+)</u),
    length: field(/ length="([1-9][0-9]*)"/u),
    signature: field(/ sparkle:edSignature="([a-zA-Z0-9+/]{86}==)"/u),
  };
  requireValue(
    Object.values(item).every(Boolean) &&
      systemVersion.test(item.minimum) &&
      Number(item.length) <= 2147483648 &&
      Buffer.from(item.signature, "base64").toString("base64") ===
        item.signature &&
      text.slice(0, text.indexOf("<!--")) === xml(item),
    "APPCAST_XML_INVALID",
  );
  validateVersion(item);
  return item;
}

function check(text, release, key) {
  const item = readFeed(text, key);
  requireValue(
    item.version === release.version &&
      item.buildVersion === release.buildVersion &&
      item.minimum === release.minimum,
    "APPCAST_VERSION_MISMATCH",
  );
  requireValue(
    item.length === String(release.bytes.length),
    "APPCAST_LENGTH_MISMATCH",
  );
  const signature = Buffer.from(item.signature, "base64");
  requireValue(
    verify(null, release.bytes, key, signature),
    "APPCAST_ARCHIVE_SIGNATURE_INVALID",
  );
}

export const feedText = (bytes) =>
  new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(bytes);

function feedFile(file) {
  const info = fs.lstatSync(file);
  requireValue(info.isFile() && info.size <= feedLimit, "APPCAST_FILE_INVALID");
  return feedText(fs.readFileSync(file));
}

/** The check of a signed release as it was read: its feed, against its package
 * and the pinned updates. It opens no file of the release. */
export function verifyReleaseFeed(
  { manifest, archive, feed },
  { team, updates = pinnedUpdates() },
) {
  judgeManifest(manifest, team);
  const release = judgeArchive(manifest, archive);
  requirePinnedUpdates(release, updates);
  check(feed, release, publicKey(updates.publicEdKey));
}

export function appcast(
  [command, ...args],
  { updates = pinnedUpdates() } = {},
) {
  const names =
    command === "make"
      ? ["release", "previous", "key", "out"]
      : ["release", "appcast", "public-key"];
  requireValue(
    ["make", "check"].includes(command) &&
      args.length === names.length &&
      names.every((name) =>
        args.some(
          (arg) =>
            arg.startsWith("--" + name + "=") && arg.length > name.length + 3,
        ),
      ),
    "APPCAST_ARGUMENT_INVALID",
  );
  const options = Object.fromEntries(
    names.map((name) => [name, { type: "string" }]),
  );
  const { values } = parseArgs({ args, options });
  let release;
  if (command === "make") {
    requireValue(
      values.key === "keychain" || path.isAbsolute(values.key),
      "APPCAST_ARGUMENT_INVALID",
    );
    release = readRelease(values.release);
    const packaged = publicKey(release.publicEdKey);
    requirePinnedUpdates(release, updates);
    if (values.previous !== "none") {
      const previous = readFeed(feedFile(values.previous), packaged);
      try {
        assertAboveLastUnsigned(release, previous);
      } catch {
        throw new Error("APPCAST_NOT_NEWER");
      }
    }
    newFile(values.out);
    // Everything that needs no private key has passed: the owner is asked now.
    const key = values.key === "keychain" ? keychain() : privateKey(values.key);
    const pub = createPublicKey(key);
    requirePackageKey(release, pub);
    const text = signFeed(
      xml({
        ...release,
        length: release.bytes.length,
        signature: signArchive(release.bytes, key),
      }),
      key,
    );
    check(text, release, pub);
    fs.writeFileSync(values.out, text, { flag: "wx" });
  } else {
    const pub = publicKey(values["public-key"]);
    release = readRelease(values.release);
    requirePackageKey(release, pub);
    check(feedFile(values.appcast), release, pub);
  }
  return {
    version: release.version,
    buildVersion: release.buildVersion,
    feedUrl: release.feedUrl,
  };
}

if (
  process.argv[1] &&
  import.meta.url === pathToFileURL(process.argv[1]).href
) {
  try {
    console.log(JSON.stringify(appcast(process.argv.slice(2))));
  } catch (error) {
    console.error(
      /^[A-Z][A-Z0-9_]+$/u.test(error.message)
        ? error.message
        : "APPCAST_INPUT_INVALID",
    );
    process.exitCode = 1;
  }
}
