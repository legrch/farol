import { execFileSync } from "node:child_process";
import fs from "node:fs/promises";
import path from "node:path";
import { isDeepStrictEqual } from "node:util";
import { snapshotTree } from "./signing-tree.mjs";
import source from "./sparkle/source.json" with { type: "json" };
import { frameworkPath, INNER_COMPONENTS } from "./signing-policy.mjs";
export { frameworkPath, source };
export const frameworkName = path.basename(frameworkPath);
const programs = INNER_COMPONENTS.filter(
  (part) => part.role === "sparkle-code",
).map((part) => path.relative(frameworkPath, part.executable));

export async function frameworkInventory(folder) {
  const { entries } = await snapshotTree(folder);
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
  return Object.fromEntries(entries);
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

export async function readUpdates(file) {
  if (file === undefined) return;
  requireValue(
    typeof file === "string" && path.isAbsolute(file),
    "UPDATES_ARGUMENT_INVALID",
  );
  const config = await readObject(file, "UPDATES_CONFIG_INVALID");
  requireValue(
    exactKeys(config, ["feedUrl", "publicEdKey", "framework"]) &&
      typeof config.framework === "string" &&
      path.isAbsolute(config.framework),
    "UPDATES_CONFIG_INVALID",
  );
  const { feedUrl, publicEdKey, framework } = config;
  checkFeed(config);
  const receipt = await readObject(
    path.join(framework, "sparkle.json"),
    "SPARKLE_RECEIPT_INVALID",
  );
  const updates = { feedUrl, publicEdKey, framework: receipt };
  await checkFramework(path.join(framework, frameworkName), updates);
  return { folder: path.join(framework, frameworkName), updates };
}

export async function checkFramework(folder, updates) {
  requireValue(
    exactKeys(updates, ["feedUrl", "publicEdKey", "framework"]),
    "UPDATES_DECLARATION_INVALID",
  );
  checkFeed(updates);
  const { files, ...pin } = updates.framework ?? {};
  requireValue(isDeepStrictEqual(pin, source), "SPARKLE_SOURCE_MISMATCH");
  let observed;
  try {
    observed = await frameworkInventory(folder);
  } catch (cause) {
    throw new Error("SPARKLE_FRAMEWORK_INVALID", { cause });
  }
  requireValue(isDeepStrictEqual(files, observed), "SPARKLE_FILES_MISMATCH");
}

export async function embedUpdates(app, { folder, updates }) {
  const target = path.join(app, frameworkPath);
  await fs.cp(folder, target, { recursive: true, verbatimSymlinks: true });
  await checkFramework(target, updates);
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
    SURequireInstallApproval: true,
    SURequireAtomicInstall: true,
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
  const keys = updateKeys(updates);
  let parsed;
  try {
    parsed = JSON.parse(
      execFileSync("/usr/bin/plutil", ["-convert", "json", "-o", "-", "-"], {
        input: xml,
        encoding: "utf8",
      }),
    );
  } catch (cause) {
    throw new Error("UPDATES_PLIST_INVALID", { cause });
  }
  const observed = Object.fromEntries(
    Object.entries(parsed).filter(([key]) => key.startsWith("SU")),
  );
  for (const key of Object.keys(keys)) {
    if (!Object.hasOwn(observed, key))
      throw new Error("UPDATES_PLIST_MISSING:" + key);
  }
  // The outer plist is produced in a single canonical XML format. Refuse
  // duplicate or extra Sparkle settings, including an alternate feed.
  const names = [...xml.matchAll(/<key\s*>\s*(SU[^<]*)<\/key>/gu)];
  requireValue(
    isDeepStrictEqual(observed, keys) &&
      names.length === Object.keys(keys).length &&
      xml.includes(updatePlist(updates)) &&
      !xml.includes("&#"),
    "UPDATES_PLIST_MISMATCH",
  );
}

export async function verifyUpdates(app, manifest, signed) {
  const { updates } = manifest;
  if (!signed && Object.hasOwn(manifest, "rawUpdates"))
    throw new Error("UPDATES_DECLARATION_INVALID");
  if (signed && !updates) throw new Error("SIGNING_UPDATES_REQUIRED");
  const folder = path.join(app, frameworkPath);
  if (updates !== undefined) {
    requireValue(
      Boolean(signed ? manifest.rawLauncher : manifest.launcher),
      "UPDATES_NATIVE_LAUNCHER_REQUIRED",
    );
    await checkFramework(folder, updates);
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
}
