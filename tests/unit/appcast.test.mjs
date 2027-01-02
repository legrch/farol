import { execFileSync } from "node:child_process";
import { createHash, generateKeyPairSync } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  appcast,
  keychainArguments,
  keychainKey,
} from "../../tooling/appcast.mjs";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import {
  productBundleName,
  productName,
} from "../../tooling/harness-identity.ts";
import {
  BUNDLE_ID,
  RESOURCES,
  LAST_UNSIGNED_RELEASE,
} from "../../tooling/signing-policy.mjs";
import { signFeed } from "../../tooling/sparkle-signature.mjs";
import {
  archiveName,
  releaseRepository,
} from "../../tooling/verify-release-assets.mjs";

// Synthetic ZIP metadata exercises the feed contract only, under a team of its
// own instead of the pinned one.
vi.mock("../../tooling/signing-policy.mjs", async (importOriginal) => ({
  ...(await importOriginal()),
  SIGNING_TEAM_ID: "TESTTEAM01",
}));

const { privateKey, publicKey } = generateKeyPairSync("ed25519");
function raw(key) {
  return Buffer.from(key.export({ format: "jwk" }).x, "base64url").toString(
    "base64",
  );
}
const pub = raw(publicKey);
const feedUrl = "https://example.org/stage/feed.xml";
let root, key, file, manifest, archive;
const make = (previous = "none", out = file) =>
  appcast([
    "make",
    "--release=" + root,
    "--previous=" + previous,
    "--key=" + key,
    "--out=" + out,
  ]);
const check = (value = pub) =>
  appcast([
    "check",
    "--release=" + root,
    "--appcast=" + file,
    "--public-key=" + value,
  ]);
const read = () => fs.readFileSync(file, "utf8");
const unsigned = () => read().split("<!--")[0];
const digest = (bytes) => createHash("sha256").update(bytes).digest("hex");

function publish(fields = {}) {
  const bytes = fs.readFileSync(archive);
  Object.assign(
    manifest,
    { archiveSize: bytes.length, archiveSha256: digest(bytes) },
    fields,
  );
  fs.writeFileSync(
    path.join(root, "farol-release.json"),
    JSON.stringify(manifest),
  );
}

function release(
  version = "1.0.0",
  buildVersion = "100",
  publicEdKey = pub,
  fields = {},
  alter = () => {},
) {
  const source = {
    version,
    buildVersion,
    updateChannel: "github-stable",
    builtAt: "2027-01-01T12:00:00.000Z",
    sourceCommit: "a".repeat(40),
    sourceTreeDigest: "d".repeat(64),
    sourceDirty: false,
  };
  const parts = { identity: createBuildIdentity(source) };
  manifest = {
    schema: "farol.github-release/2",
    signing: "developer-id",
    notarized: true,
    teamId: "TESTTEAM01",
    version,
    buildVersion,
    repository: releaseRepository,
    archiveName: archiveName(version),
    bundleId: BUNDLE_ID,
    product: productName,
    channel: "stable",
    platform: "darwin",
    arch: "arm64",
    sourceDirty: false,
    sourceCommit: source.sourceCommit,
    buildId: parts.identity.buildId,
    artifactSha256: "c".repeat(64),
    sourceTreeDigest: source.sourceTreeDigest,
  };
  archive = path.join(root, manifest.archiveName);
  parts.build = {
    version,
    buildId: manifest.buildId,
    bundleId: BUNDLE_ID,
    updates: { publicEdKey, feedUrl },
  };
  const artifact = {
    ...manifest,
    schema: 8,
    signing: {
      kind: manifest.signing,
      teamId: manifest.teamId,
      identifier: BUNDLE_ID,
    },
    ...fields,
  };
  parts.plist = {
    SUFeedURL: feedUrl,
    SUPublicEDKey: publicEdKey,
    CFBundleIdentifier: BUNDLE_ID,
    CFBundleShortVersionString: version,
    CFBundleVersion: buildVersion,
    LSMinimumSystemVersion: "13.4.1",
  };
  alter(parts, source);
  execFileSync(
    "/usr/bin/python3",
    [
      "-I",
      "-c",
      `
import json, plistlib, sys, zipfile
build, info, artifact, identity = json.load(sys.stdin)
with zipfile.ZipFile(sys.argv[1],"w") as archive:
    archive.writestr("artifact.json",json.dumps(artifact))
    archive.writestr(sys.argv[2], json.dumps(build))
    archive.writestr(sys.argv[3], plistlib.dumps(info))
    archive.writestr(sys.argv[4], json.dumps(identity))
    archive.writestr("payload",bytes(range(256)))
`,
      archive,
      `${productBundleName}/${RESOURCES}/build-manifest.json`,
      `${productBundleName}/Contents/Info.plist`,
      `${productBundleName}/${RESOURCES}/build-identity.json`,
    ],
    {
      input: JSON.stringify([
        parts.build,
        parts.plist,
        artifact,
        parts.identity,
      ]),
    },
  );
  publish();
}

beforeEach(() => {
  root = fs.mkdtempSync(path.join(os.tmpdir(), "appcast-"));
  key = path.join(root, "private.pem");
  file = path.join(root, "appcast.xml");
  fs.writeFileSync(key, privateKey.export({ format: "pem", type: "pkcs8" }), {
    mode: 0o600,
  });
  release();
});
afterEach(() => fs.rmSync(root, { recursive: true, force: true }));

it("makes and checks one signed item, reports the package URL and refuses overwrite", () => {
  expect(make()).toEqual({ version: "1.0.0", buildVersion: "100", feedUrl });
  const text = read();
  expect(text.match(/<item>/gu)).toHaveLength(1);
  expect(text).toContain(
    `<sparkle:bundleIdentifier>${BUNDLE_ID}</sparkle:bundleIdentifier>`,
  );
  expect(text).toContain("<sparkle:version>100</sparkle:version>");
  expect(text).toContain(
    "<sparkle:shortVersionString>1.0.0</sparkle:shortVersionString>",
  );
  expect(text).toContain(
    "<sparkle:minimumSystemVersion>13.4.1</sparkle:minimumSystemVersion>",
  );
  expect(text).toContain(
    "<sparkle:hardwareRequirements>arm64</sparkle:hardwareRequirements>",
  );
  expect(text).toContain(
    `https://github.com/${releaseRepository}/releases/download/v1.0.0/${manifest.archiveName}`,
  );
  expect(text).not.toContain(feedUrl);
  expect(check().feedUrl).toBe(feedUrl);
  expect(() => make()).toThrow("APPCAST_OUTPUT_INVALID");
  expect(read()).toBe(text);
  release("1.0.1", "101");
  expect(make(file, path.join(root, "next.xml")).version).toBe("1.0.1");
});

it.each([
  ["another plist key", ({ plist }) => (plist.SUPublicEDKey = "other")],
  ["another plist feed", ({ plist }) => (plist.SUFeedURL += "2")],
  ["no plist key", ({ plist }) => delete plist.SUPublicEDKey],
  ["no plist feed", ({ plist }) => delete plist.SUFeedURL],
  ["another build ID", ({ build }) => (build.buildId = "b".repeat(64))],
  ["a broken identity", ({ identity }) => (identity.buildId = "b".repeat(64))],
  ["no identity", (parts) => (parts.identity = null)],
  ...Object.entries({
    buildVersion: "101",
    sourceCommit: "b".repeat(40),
    builtAt: "2027-01-01T12:00:01.000Z",
    updateChannel: "github-owner-beta",
  }).map(([name, value]) => [
    "the identity of another " + name,
    (parts, source) => {
      parts.identity = createBuildIdentity({
        ...source,
        ...(name === "updateChannel" ? { version: "1.0.0-owner.beta.1" } : {}),
        [name]: value,
      });
    },
  ]),
])("refuses a package with %s", (_, alter) => {
  make();
  release("1.0.0", "100", pub, {}, alter);
  expect(() => check()).toThrow("APPCAST_PACKAGE_INVALID");
  expect(() => make("none", path.join(root, "next.xml"))).toThrow(
    "APPCAST_PACKAGE_INVALID",
  );
});

it.each([
  ["replayed version", "1.0.0", "101"],
  ["lower version", "0.9.9", "101"],
  ["replayed build", "2.0.0", "100"],
  ["lower build", "2.0.0", "99"],
])("refuses a %s against the previous signed feed", (_, version, build) => {
  make();
  release(version, build);
  const out = path.join(root, "next.xml");
  expect(() => make(file, out)).toThrow("APPCAST_NOT_NEWER");
  expect(fs.existsSync(out)).toBe(false);
});

it.each([
  [LAST_UNSIGNED_RELEASE.version, "110"],
  ["1.0.0", LAST_UNSIGNED_RELEASE.buildVersion],
])("requires %s build %s to clear both unsigned floors", (version, build) => {
  publish({ version, buildVersion: build });
  expect(() => make()).toThrow("SIGNED_VERSION_NOT_ABOVE_UNSIGNED");
});

it.each([
  { schema: "farol.github-release/1", signing: "unsigned", notarized: false },
  { signing: "unsigned" },
  { notarized: false },
  { teamId: "OTHERTEAM1" },
])("requires a signed, notarized release from the pinned team %j", (fields) => {
  publish(fields);
  expect(() => make()).toThrow("APPCAST_SIGNED_RELEASE_REQUIRED");
});

it.each([
  { archiveName: "other.zip" },
  { repository: "other/repo" },
  { arch: "x64" },
  { channel: "owner-beta" },
])("refuses a different release identity %j", (fields) => {
  publish(fields);
  expect(() => make()).toThrow("APPCAST_RELEASE_INVALID");
});

it.each(["1.0.0-owner.beta.1", "01.0.0", "18446744073709551616.0.0"])(
  "refuses an incompatible version %s",
  (version) => {
    publish({ version });
    expect(() => make()).toThrow("APPCAST_VERSION_INVALID");
  },
);

it("refuses an unsigned package behind a signed release manifest", () => {
  release("1.0.0", "100", pub, {
    schema: 7,
    signing: { kind: "unsigned" },
    notarized: false,
  });
  expect(() => make()).toThrow("APPCAST_SIGNED_PACKAGE_REQUIRED");
});
it("requires the signing key embedded in the ZIP", () => {
  release("1.0.0", "100", raw(generateKeyPairSync("ed25519").publicKey));
  expect(() => make()).toThrow("APPCAST_PACKAGE_KEY_MISMATCH");
});
it("requires the checking key embedded in the ZIP", () => {
  make();
  expect(() => check(raw(generateKeyPairSync("ed25519").publicKey))).toThrow(
    "APPCAST_PACKAGE_KEY_MISMATCH",
  );
  expect(() => check(pub.trimEnd().slice(0, -1))).toThrow(
    "APPCAST_PUBLIC_KEY_INVALID",
  );
});

it("refuses another signer's previous feed", () => {
  make();
  fs.writeFileSync(
    file,
    signFeed(unsigned(), generateKeyPairSync("ed25519").privateKey),
  );
  expect(() => make(file)).toThrow("APPCAST_SIGNATURE_INVALID");
});

it("detects a changed ZIP byte even after the manifest digest is updated", () => {
  make();
  const bytes = fs.readFileSync(archive);
  bytes[bytes.indexOf(Buffer.from([0, 1, 2, 3, 4, 5, 6, 7]))] ^= 1;
  fs.writeFileSync(archive, bytes);
  expect(() => check()).toThrow("APPCAST_ARCHIVE_DIGEST_INVALID");
  publish();
  expect(() => check()).toThrow("APPCAST_ARCHIVE_SIGNATURE_INVALID");
});

it("refuses a false release size", () => {
  publish({ archiveSize: 1 });
  expect(() => make()).toThrow("APPCAST_ARCHIVE_SIZE_INVALID");
});

it("refuses unreadable ZIP contents even when the size and digest match", () => {
  fs.writeFileSync(archive, "broken");
  publish();
  expect(() => make()).toThrow("APPCAST_PACKAGE_INVALID");
});

it("refuses a malformed previous item even with a valid feed signature", () => {
  make();
  fs.writeFileSync(
    file,
    signFeed(unsigned().replace("13.4.1", "13..1"), privateKey),
  );
  expect(() => make(file)).toThrow("APPCAST_XML_INVALID");
});

it.each([
  ["length", / length="\d+"/u, ' length="2"', "APPCAST_LENGTH_MISMATCH"],
  ["version", "1.0.0</sparkle", "1.0.1</sparkle", "APPCAST_XML_INVALID"],
  ["build", ">100<", ">101<", "APPCAST_VERSION_MISMATCH"],
  ["minimum OS", "13.4.1", "14.0", "APPCAST_VERSION_MISMATCH"],
  ["extra element", "<item>", "<item><link/>", "APPCAST_XML_INVALID"],
  ["extra attribute", "<item>", '<item extra="yes">', "APPCAST_XML_INVALID"],
  ["second item", "</item>", "</item><item/>", "APPCAST_XML_INVALID"],
  ["URL", "github.com", "example.org", "APPCAST_XML_INVALID"],
  [
    "archive signature",
    /edSignature="[^"]+"/u,
    `edSignature="${Buffer.alloc(64).toString("base64")}"`,
    "APPCAST_ARCHIVE_SIGNATURE_INVALID",
  ],
])(
  "checks a validly signed feed with a changed %s",
  (_, pattern, value, code) => {
    make();
    fs.writeFileSync(
      file,
      signFeed(unsigned().replace(pattern, value), privateKey),
    );
    expect(() => check()).toThrow(code);
  },
);

it("refuses an unsigned feed", () => {
  make();
  fs.writeFileSync(file, unsigned());
  expect(() => check()).toThrow("APPCAST_SIGNATURE_INVALID");
});
it("refuses a changed feed", () => {
  make();
  fs.writeFileSync(file, read().replace("13.4.1", "14.0"));
  expect(() => check()).toThrow("APPCAST_SIGNATURE_INVALID");
});
it.each([0o640, 0o604])("refuses a loose key with mode %i", (mode) => {
  fs.chmodSync(key, mode);
  expect(() => make()).toThrow("APPCAST_KEY_FILE_INVALID");
});
it("refuses a symbolic link to the key", () => {
  const link = key + ".link";
  fs.symlinkSync(key, link);
  key = link;
  expect(() => make()).toThrow("APPCAST_KEY_FILE_INVALID");
});
it("refuses a key owned by someone else", () => {
  const uid = vi.spyOn(process, "getuid").mockReturnValue(process.getuid() + 1);
  try {
    expect(() => make()).toThrow("APPCAST_KEY_FILE_INVALID");
  } finally {
    uid.mockRestore();
  }
});
it("refuses multiple keys and hides malformed PEM input", () => {
  fs.appendFileSync(key, fs.readFileSync(key));
  expect(() => make()).toThrow(/^APPCAST_KEY_FILE_INVALID$/u);
  fs.writeFileSync(key, "private fixture contents");
  expect(() => make()).toThrow(/^APPCAST_KEY_FILE_INVALID$/u);
});
it("refuses caller-supplied URLs", () => {
  expect(() => appcast(["make", "--url=https://example.org/"])).toThrow(
    "APPCAST_ARGUMENT_INVALID",
  );
});

// The keychain itself is never read here: it would ask the owner.
const pkcs8 = privateKey.export({ format: "der", type: "pkcs8" });
const seed = pkcs8.subarray(-32).toString("base64");

it("takes the keychain value as the seed of the same key", () => {
  for (const output of [seed + "\n", seed]) {
    const parsed = keychainKey(output);
    expect(parsed.export({ format: "der", type: "pkcs8" })).toEqual(pkcs8);
  }
});

const zeros = Buffer.alloc(32).toString("base64");
it.each([
  ["a short value", Buffer.alloc(31).toString("base64") + "\n"],
  ["a long value", Buffer.alloc(33).toString("base64") + "\n"],
  ["a value that is not canonical", zeros.slice(0, -2) + "B=\n"],
  ["no padding", zeros.slice(0, -1) + "\n"],
  ["two lines", `${zeros}\n${zeros}\n`],
  ["an empty second line", zeros + "\n\n"],
  ["nothing", ""],
  ["an empty line", "\n"],
  ["trailing spaces", zeros + "  \n"],
  ["leading spaces", " " + zeros + "\n"],
])("refuses a keychain value with %s", (_, output) => {
  expect(() => keychainKey(output)).toThrow(/^APPCAST_KEYCHAIN_KEY_INVALID$/u);
});

it("asks the login keychain alone", () => {
  expect(keychainArguments("/Users/owner")).toEqual([
    "find-generic-password",
    "-s",
    "https://sparkle-project.org",
    "-a",
    "farol",
    "-w",
    "/Users/owner/Library/Keychains/login.keychain-db",
  ]);
});

it("refuses a malformed packaged key before the key is read", () => {
  release("1.0.0", "100", pub.slice(0, -2));
  key = path.join(root, "absent.pem");
  expect(() => make()).toThrow("APPCAST_PUBLIC_KEY_INVALID");
});

it.each(["private.pem", "./keychain", "Keychain"])(
  "refuses the key argument %s",
  (value) => {
    key = value;
    expect(() => make()).toThrow("APPCAST_ARGUMENT_INVALID");
  },
);

it("reads the key only after the release, previous feed and output pass", () => {
  make();
  const previous = file;
  const next = path.join(root, "next.xml");
  key = path.join(root, "absent.pem");
  expect(() => make(previous, next)).toThrow("APPCAST_NOT_NEWER");
  release("1.0.1", "101");
  expect(() => make(previous, previous)).toThrow("APPCAST_OUTPUT_INVALID");
  expect(() => make(previous, path.join(root, "no", "feed.xml"))).toThrow(
    "APPCAST_OUTPUT_INVALID",
  );
  expect(() => make(previous, next + "/")).toThrow("APPCAST_OUTPUT_INVALID");
  expect(() => make(previous, next)).toThrow("APPCAST_KEY_FILE_INVALID");
  publish({ arch: "x64" });
  expect(() => make(previous, next)).toThrow("APPCAST_RELEASE_INVALID");
});
