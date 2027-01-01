import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { isDeepStrictEqual } from "node:util";
import { TREE_DIGEST_VERSION } from "./artifact-digest.mjs";
import { requireApprovedNativeToolchain } from "./native-toolchain.mjs";
import { snapshotTree } from "./signing-tree.mjs";
import source from "./sparkle/source.json" with { type: "json" };
import { frameworkPath, INNER_COMPONENTS } from "./signing-policy.mjs";
export { frameworkPath, source };
export const frameworkName = path.basename(frameworkPath);
const programs = INNER_COMPONENTS.filter(
  (part) => part.role === "sparkle-code",
).map((part) => path.relative(frameworkPath, part.executable));

export async function measureFramework(folder) {
  const { entries, digest } = await snapshotTree(folder);
  for (const name of programs) {
    const item = entries.get(name);
    if (item?.kind !== "file" || !(item.mode & 0o111))
      throw new Error("SPARKLE_PROGRAM_MISSING:" + name);
  }
  for (const name of entries.keys()) {
    if (
      /(^|\/)(Headers|PrivateHeaders|Modules|XPCServices)(\/|$)/u.test(name) ||
      name.endsWith(".nib")
    )
      throw new Error("SPARKLE_UNEXPECTED_COMPONENT:" + name);
  }
  return { files: Object.fromEntries(entries), digest };
}

export async function frameworkInventory(folder) {
  return (await measureFramework(folder)).files;
}

// Replay the v2 tree records from the unsigned receipt. Signing has replaced
// the programs, so only their content hashes are available at this stage.
function inventoryDigest(files, root = "") {
  const hash = createHash("sha256").update(TREE_DIGEST_VERSION + "\0");
  function u32(value) {
    const bytes = Buffer.alloc(4);
    bytes.writeUInt32BE(value);
    hash.update(bytes);
  }
  function text(value) {
    u32(Buffer.byteLength(value));
    hash.update(value);
  }
  const entries = Object.keys(files).sort();
  const children = new Map();
  for (const name of entries) {
    const parent = path.dirname(name);
    if (!children.has(parent)) children.set(parent, []);
    children.get(parent).push(name);
  }
  let visited = 0;
  function walk(directory) {
    for (const name of children.get(directory) ?? []) {
      const { kind, mode, content, size } = files[name] ?? {};
      requireValue(
        Number.isInteger(mode) &&
          mode >= 0 &&
          mode <= 0o7777 &&
          path.normalize(name) === name &&
          !path.isAbsolute(name) &&
          (kind === "file"
            ? Number.isSafeInteger(size) && size >= 0
            : size === 0),
        "SPARKLE_FRAMEWORK_UNTRUSTED",
      );
      visited++;
      text(path.relative(root, name));
      if (kind === "directory") hash.update("d");
      else if (kind === "file") hash.update("f");
      else if (kind === "symlink") hash.update("l");
      else throw new Error("SPARKLE_FRAMEWORK_UNTRUSTED");
      u32(mode);
      if (kind === "directory") {
        requireValue(content === null, "SPARKLE_FRAMEWORK_UNTRUSTED");
        walk(name);
      } else if (kind === "symlink") {
        requireValue(
          typeof content === "string",
          "SPARKLE_FRAMEWORK_UNTRUSTED",
        );
        text(content);
      } else {
        requireValue(
          typeof content === "string" && /^[0-9a-f]{64}$/u.test(content),
          "SPARKLE_FRAMEWORK_UNTRUSTED",
        );
        hash.update(Buffer.from(content, "hex"));
      }
    }
  }
  walk(root || ".");
  requireValue(
    root || visited === entries.length,
    "SPARKLE_FRAMEWORK_UNTRUSTED",
  );
  return hash.digest("hex");
}

function rawSparkleMeasurements(files, treeSha256) {
  requireValue(
    inventoryDigest(files) === treeSha256,
    "SPARKLE_FRAMEWORK_UNTRUSTED",
  );
  const measurements = new Map();
  for (const { role, path: name, executable } of INNER_COMPONENTS) {
    if (role !== "sparkle-code") continue;
    const relative = path.relative(frameworkPath, name);
    if (name === executable) {
      const { size, content } = files[relative];
      measurements.set(name, { kind: "file", size, sha256: content });
    } else {
      measurements.set(name, {
        kind: "tree",
        version: TREE_DIGEST_VERSION,
        sha256: inventoryDigest(files, relative),
      });
    }
  }
  return measurements;
}

function requireValue(condition, code) {
  if (!condition) throw new Error(code);
}

function exactKeys(value, keys) {
  return (
    value &&
    typeof value === "object" &&
    !Array.isArray(value) &&
    isDeepStrictEqual(Object.keys(value).sort(), keys.sort())
  );
}

export function updateArgument(args, native) {
  const choices = args.filter((arg) => arg.startsWith("--updates"));
  if (!choices.length) return;
  if (!native) throw new Error("UPDATES_NATIVE_LAUNCHER_REQUIRED");
  const file = choices[0].slice("--updates=".length);
  requireValue(
    choices.length === 1 &&
      choices[0].startsWith("--updates=") &&
      path.isAbsolute(file),
    "UPDATES_ARGUMENT_INVALID",
  );
  return file;
}

function checkFeed({ feedUrl, publicEdKey }) {
  const url =
    typeof feedUrl === "string" && URL.canParse(feedUrl)
      ? new URL(feedUrl)
      : null;
  requireValue(
    url?.protocol === "https:" &&
      /^https:\/\/[^/]/iu.test(feedUrl) &&
      !url.username &&
      !url.password &&
      !/[?#\\\s\p{Cc}]/u.test(feedUrl) &&
      !feedUrl.split("/")[2].includes("@"),
    "UPDATES_FEED_INVALID",
  );
  requireValue(
    typeof publicEdKey === "string" &&
      /^[A-Za-z0-9+/]{43}=$/u.test(publicEdKey) &&
      Buffer.from(publicEdKey, "base64").toString("base64") === publicEdKey,
    "UPDATES_KEY_INVALID",
  );
}

async function readObject(file, code) {
  try {
    return JSON.parse(await fs.readFile(file, "utf8"));
  } catch (cause) {
    throw new Error(code, { cause });
  }
}

async function outsidePackage(input, packageRoot) {
  const output = await fs.realpath(packageRoot).catch((error) => {
    if (error.code !== "ENOENT") throw error;
  });
  if (!output) return;
  const real = await fs.realpath(input);
  requireValue(
    real !== output && !real.startsWith(output + path.sep),
    "UPDATES_INPUT_IN_OUTPUT",
  );
}

export async function readUpdates(
  file,
  { treeSha256 = source.treeSha256, packageRoot } = {},
) {
  if (file === undefined) return;
  requireValue(
    typeof file === "string" && path.isAbsolute(file),
    "UPDATES_ARGUMENT_INVALID",
  );
  if (packageRoot) await outsidePackage(file, packageRoot);
  const config = await readObject(file, "UPDATES_CONFIG_INVALID");
  requireValue(
    exactKeys(config, ["feedUrl", "publicEdKey", "framework"]) &&
      typeof config.framework === "string" &&
      path.isAbsolute(config.framework),
    "UPDATES_CONFIG_INVALID",
  );
  const { feedUrl, publicEdKey, framework } = config;
  const folder = path.join(framework, frameworkName);
  const receiptPath = path.join(framework, "sparkle.json");
  checkFeed(config);
  if (packageRoot) {
    await outsidePackage(framework, packageRoot);
    await outsidePackage(receiptPath, packageRoot);
    await outsidePackage(folder, packageRoot);
  }
  const receipt = await readObject(receiptPath, "SPARKLE_RECEIPT_INVALID");
  const updates = { feedUrl, publicEdKey, framework: receipt };
  await checkFramework(folder, updates, treeSha256);
  return { folder, updates };
}

export async function checkFramework(
  folder,
  updates,
  treeSha256 = source.treeSha256,
  signed = false,
) {
  requireValue(
    exactKeys(updates, ["feedUrl", "publicEdKey", "framework"]),
    "UPDATES_DECLARATION_INVALID",
  );
  checkFeed(updates);
  const { files, ...pin } = updates.framework ?? {};
  let observed;
  try {
    observed = await measureFramework(folder);
  } catch (cause) {
    throw new Error("SPARKLE_FRAMEWORK_INVALID", { cause });
  }
  requireValue(
    signed || observed.digest === treeSha256,
    "SPARKLE_FRAMEWORK_UNTRUSTED",
  );
  requireValue(
    isDeepStrictEqual(pin, { ...source, treeSha256 }),
    "SPARKLE_SOURCE_MISMATCH",
  );
  requireValue(
    isDeepStrictEqual(files, observed.files),
    "SPARKLE_FILES_MISMATCH",
  );
}

export async function embedUpdates(
  app,
  { folder, updates },
  treeSha256 = source.treeSha256,
) {
  const target = path.join(app, frameworkPath);
  await fs.cp(folder, target, { recursive: true, verbatimSymlinks: true });
  await checkFramework(target, updates, treeSha256);
}

export const notice = async () =>
  "Sparkle " +
  source.tag +
  " (with the install approval patch)\n" +
  (await fs.readFile(new URL("./sparkle/LICENSE", import.meta.url), "utf8"));

export function updateKeys(updates) {
  if (!updates) return {};
  return {
    SUFeedURL: updates.feedUrl,
    SUPublicEDKey: updates.publicEdKey,
    SUVerifyUpdateBeforeExtraction: true,
    SURequireSignedFeed: true,
    SURequireFeedBundleIdentifier: true,
    SUEnableAutomaticChecks: false,
    SUAutomaticallyUpdate: false,
    SUAllowsAutomaticUpdates: false,
    SUAllowsKeyRotationBeforeExtraction: false,
    SUEnableSystemProfiling: false,
    SUSignedFeedFailureExpirationInterval: 0,
  };
}

export function updatePlist(updates) {
  return Object.entries(updateKeys(updates))
    .map(([key, value]) => {
      let xml;
      if (typeof value === "string")
        xml =
          "<string>" +
          value
            .replaceAll("&", "&amp;")
            .replaceAll("<", "&lt;")
            .replaceAll(">", "&gt;") +
          "</string>";
      else if (typeof value === "boolean") xml = value ? "<true/>" : "<false/>";
      else xml = "<integer>" + value + "</integer>";
      return "  <key>" + key + "</key>\n  " + xml + "\n";
    })
    .join("");
}

export function checkUpdatePlist(xml, updates) {
  const keys = Object.keys(updateKeys(updates));
  requireValue(
    !/<!--|<!\[CDATA\[|<!ENTITY|&#|<!DOCTYPE[^>]*\[|<key[^>]/u.test(xml),
    "UPDATES_PLIST_MISMATCH",
  );
  const names = [...xml.matchAll(/<key\s*>\s*(SU[^<]*)<\/key\s*>/gu)].map(
    (match) => match[1].trim(),
  );
  for (const key of keys) {
    if (!names.includes(key)) throw new Error("UPDATES_PLIST_MISSING:" + key);
  }
  requireValue(
    isDeepStrictEqual(names.sort(), keys.sort()) &&
      xml.endsWith(updatePlist(updates) + "</dict>\n</plist>\n"),
    "UPDATES_PLIST_MISMATCH",
  );
}

export async function verifyUpdates(
  app,
  manifest,
  signed,
  treeSha256 = source.treeSha256,
) {
  const { updates } = manifest;
  if (!signed && Object.hasOwn(manifest, "rawUpdates"))
    throw new Error("UPDATES_DECLARATION_INVALID");
  if (signed && !updates) throw new Error("SIGNING_UPDATES_REQUIRED");
  let rawMeasurements;
  const folder = path.join(app, frameworkPath);
  if (updates !== undefined) {
    requireValue(
      Boolean(signed ? manifest.rawLauncher : manifest.launcher),
      "UPDATES_NATIVE_LAUNCHER_REQUIRED",
    );
    const launcher = signed ? manifest.rawLauncher : manifest.launcher;
    requireApprovedNativeToolchain(launcher.nativeToolchain);
    await checkFramework(folder, updates, treeSha256, signed);
    if (signed) {
      const files = manifest.rawUpdates?.framework?.files;
      requireValue(files, "SIGNED_UPDATES_MISMATCH");
      rawMeasurements = rawSparkleMeasurements(files, treeSha256);
    }
    const notices = await fs.readFile(
      path.join(app, "Contents/Resources/app/THIRD_PARTY_NOTICES.txt"),
      "utf8",
    );
    requireValue(notices.includes(await notice()), "UPDATES_NOTICE_MISSING");
  } else {
    const framework = await fs.lstat(folder).catch((error) => {
      if (error.code !== "ENOENT") throw error;
    });
    requireValue(!framework, "UPDATES_UNDECLARED");
  }
  checkUpdatePlist(
    await fs.readFile(path.join(app, "Contents/Info.plist"), "utf8"),
    updates,
  );
  return rawMeasurements;
}
