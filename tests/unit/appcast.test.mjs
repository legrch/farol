import { createHash, generateKeyPairSync } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  appcast,
  keychainArguments,
  keychainKey,
} from "../../tooling/appcast.mjs";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import {
  archiveName,
  pinnedUpdates,
  releaseRepository,
} from "../../tooling/release-assets.mjs";
import {
  BUNDLE_ID,
  LAST_UNSIGNED_RELEASE,
} from "../../tooling/signing-policy.mjs";
import { signFeed } from "../../tooling/sparkle-signature.mjs";
import { verifyReleaseAssets } from "../../tooling/verify-release-assets.mjs";
import {
  publishManifest,
  writeSignedRelease,
} from "../support/signed-release.mjs";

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
// The updates that a test release is pinned to, in place of the real ones.
const updates = { publicEdKey: pub, feedUrl };
let root, keys, key, file, manifest, archive;
const make = (previous = "none", out = file, pins = updates) =>
  appcast(
    [
      "make",
      "--release=" + root,
      "--previous=" + previous,
      "--key=" + key,
      "--out=" + out,
    ],
    { updates: pins },
  );
const check = (value = pub) =>
  appcast([
    "check",
    "--release=" + root,
    "--appcast=" + file,
    "--public-key=" + value,
  ]);
const read = () => fs.readFileSync(file, "utf8");
const unsigned = () => read().split("<!--")[0];
const publish = (fields) => publishManifest(root, manifest, fields);

function release(
  version = "1.0.0",
  buildVersion = "100",
  publicEdKey = pub,
  fields = {},
  alter = () => {},
) {
  manifest = writeSignedRelease(root, {
    version,
    buildVersion,
    publicEdKey,
    feedUrl,
    teamId: "TESTTEAM01",
    fields,
    alter,
  });
  archive = path.join(root, manifest.archiveName);
}

beforeEach(() => {
  root = fs.mkdtempSync(path.join(os.tmpdir(), "appcast-"));
  // Outside the release directory, whose set of files is exact.
  keys = fs.mkdtempSync(path.join(os.tmpdir(), "appcast-key-"));
  key = path.join(keys, "private.pem");
  file = path.join(root, "appcast.xml");
  fs.writeFileSync(key, privateKey.export({ format: "pem", type: "pkcs8" }), {
    mode: 0o600,
  });
  release();
});
afterEach(() => {
  for (const directory of [root, keys])
    fs.rmSync(directory, { recursive: true, force: true });
});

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
  const other = raw(generateKeyPairSync("ed25519").publicKey);
  release("1.0.0", "100", other);
  expect(() => make("none", file, { publicEdKey: other, feedUrl })).toThrow(
    "APPCAST_PACKAGE_KEY_MISMATCH",
  );
  expect(fs.existsSync(file)).toBe(false);
});
it.each([
  ["the pinned key and feed", undefined, "APPCAST_PACKAGE_KEY_MISMATCH"],
  [
    "another key",
    {
      feedUrl,
      publicEdKey: raw(generateKeyPairSync("ed25519").publicKey),
    },
    "APPCAST_PACKAGE_KEY_MISMATCH",
  ],
  [
    "another feed",
    { publicEdKey: pub, feedUrl: feedUrl + "2" },
    "APPCAST_PACKAGE_FEED_MISMATCH",
  ],
])(
  "makes no feed and reads no key for a package that lacks %s",
  (_, pins, code) => {
    key = path.join(keys, "absent.pem");
    expect(() =>
      appcast(
        [
          "make",
          "--release=" + root,
          "--previous=none",
          "--key=" + key,
          "--out=" + file,
        ],
        { updates: pins },
      ),
    ).toThrow(code);
    expect(fs.existsSync(file)).toBe(false);
  },
);
it("pins the update key and feed of the product", () => {
  // Named so that the secret scan does not take the public half for a secret.
  const published = "vPEAeym3YD7xpwNWB6rrQp6I+WpHmwLs3vnZAIz0jZ4=";
  expect(pinnedUpdates()).toEqual({
    publicEdKey: published,
    feedUrl:
      "https://github.com/legrch/farol/releases/latest/download/appcast.xml",
  });
});

describe("the feed of a signed release directory", () => {
  const verify = (fields = {}) =>
    verifyReleaseAssets(root, {
      version: "1.0.0",
      head: "a".repeat(40),
      updates,
      ...fields,
    });
  const sums = () =>
    fs.writeFileSync(
      path.join(root, "SHA256SUMS"),
      `${manifest.archiveSha256}  ${manifest.archiveName}\n`,
    );
  const sign = (pattern, value, signer = privateKey) =>
    fs.writeFileSync(
      file,
      signFeed(unsigned().replace(pattern, value), signer),
    );
  beforeEach(() => {
    sums();
    make();
  });

  it("passes with the four files", async () => {
    await expect(verify()).resolves.toEqual([
      manifest.archiveName,
      "farol-release.json",
      "SHA256SUMS",
      "appcast.xml",
    ]);
  });
  it("is required", async () => {
    fs.rmSync(file);
    await expect(verify()).rejects.toThrow("RELEASE_FEED_REQUIRED");
  });
  // The four files as they are now, to put in place of those under judgment.
  const held = () =>
    new Map(
      fs
        .readdirSync(root)
        .map((name) => [name, fs.readFileSync(path.join(root, name))]),
    );
  const replace = (files) => {
    for (const [name, bytes] of files) {
      // A new file at the same name: an open descriptor keeps the earlier one.
      fs.writeFileSync(path.join(root, name + ".new"), bytes);
      fs.renameSync(path.join(root, name + ".new"), path.join(root, name));
    }
  };
  // Another release of the same version, signed and complete by itself.
  const other = async () => {
    const first = held();
    fs.rmSync(file);
    release("1.0.0", "100", pub, {}, ({ plist }) => {
      plist.LSMinimumSystemVersion = "14.0";
    });
    sums();
    make();
    await expect(verify()).resolves.toBeTruthy();
    const second = held();
    replace(first);
    return second;
  };
  // The verifier reads the manifest, the feed, the sums and the archive, and
  // closes each. The replacement comes behind one of these.
  it.each([
    ["the manifest", 1, "RELEASE_CHECKSUMS_INVALID"],
    ["the feed", 2, "RELEASE_CHECKSUMS_INVALID"],
    ["the checksums", 3, /RELEASE_ARCHIVE_(SIZE|DIGEST)_INVALID/u],
    ["the archive", 4, null],
  ])(
    "judges one reading when another release arrives after %s",
    async (_, point, code) => {
      const second = await other();
      const open = vi.spyOn(fs, "openSync");
      const close = fs.closeSync.bind(fs);
      let closed = 0;
      const spy = vi.spyOn(fs, "closeSync").mockImplementation((fd) => {
        close(fd);
        if (++closed === point) replace(second);
      });
      try {
        if (code) await expect(verify()).rejects.toThrow(code);
        else await expect(verify()).resolves.toHaveLength(4);
        const opened = open.mock.calls
          .map(([name]) => String(name))
          .filter((name) => name.startsWith(root + path.sep))
          .filter((name) => !name.endsWith(".new"));
        expect(new Set(opened).size).toBe(opened.length);
      } finally {
        open.mockRestore();
        spy.mockRestore();
      }
    },
  );
  it.each([
    ["it was read", 1, null],
    ["nothing", 0, "RELEASE_CANDIDATE_MANIFEST_DIGEST_MISMATCH"],
  ])(
    "checks an expected digest on the manifest that it judges: replaced after %s",
    async (_, point, code) => {
      const manifestFile = path.join(root, "farol-release.json");
      const manifestSha256 = createHash("sha256")
        .update(fs.readFileSync(manifestFile))
        .digest("hex");
      const second = await other();
      if (point === 0) replace(second);
      const close = fs.closeSync.bind(fs);
      let closed = 0;
      const spy = vi.spyOn(fs, "closeSync").mockImplementation((fd) => {
        close(fd);
        if (++closed === point)
          replace([["farol-release.json", second.get("farol-release.json")]]);
      });
      try {
        if (code)
          await expect(verify({ manifestSha256 })).rejects.toThrow(code);
        else await expect(verify({ manifestSha256 })).resolves.toHaveLength(4);
      } finally {
        spy.mockRestore();
      }
    },
  );

  it.each([
    ["too large", () => fs.appendFileSync(file, " ".repeat(16384))],
    ["empty", () => fs.writeFileSync(file, "")],
    [
      "a link",
      () => {
        const other = path.join(keys, "feed.xml");
        fs.renameSync(file, other);
        fs.symlinkSync(other, file);
      },
    ],
  ])("is refused when it is %s", async (_, alter) => {
    alter();
    await expect(verify()).rejects.toThrow("RELEASE_ASSET_FILE_INVALID");
  });
  it.each([
    [
      "APPCAST_SIGNATURE_INVALID",
      "no signature",
      () => fs.writeFileSync(file, unsigned()),
    ],
    [
      "APPCAST_SIGNATURE_INVALID",
      "another signer",
      () => sign("", "", generateKeyPairSync("ed25519").privateKey),
    ],
    ["APPCAST_VERSION_MISMATCH", "another build", () => sign(">100<", ">101<")],
    [
      "APPCAST_VERSION_MISMATCH",
      "another minimum system",
      () => sign("13.4.1", "14.0"),
    ],
    [
      "APPCAST_LENGTH_MISMATCH",
      "another length",
      () => sign(/ length="\d+"/u, ' length="2"'),
    ],
    [
      "APPCAST_ARCHIVE_SIGNATURE_INVALID",
      "another archive signature",
      () =>
        sign(
          /edSignature="[^"]+"/u,
          `edSignature="${Buffer.alloc(64).toString("base64")}"`,
        ),
    ],
  ])("is refused with %s: %s", async (code, _, alter) => {
    alter();
    await expect(verify()).rejects.toThrow(code);
  });
  it.each([
    ["APPCAST_PACKAGE_KEY_MISMATCH", { updates: undefined }],
    [
      "APPCAST_PACKAGE_FEED_MISMATCH",
      { updates: { publicEdKey: pub, feedUrl: feedUrl + "2" } },
    ],
  ])(
    "is refused with %s for a package of other updates",
    async (code, pins) => {
      await expect(verify(pins)).rejects.toThrow(code);
    },
  );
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
