import nativeToolchain from "../../tooling/native-toolchain.json" with { type: "json" };
import fs from "node:fs/promises";
import path from "node:path";
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { afterEach, beforeEach, describe, it, expect } from "vitest";
import { launcherChoice } from "../../tooling/native-launcher.mjs";
import { treeDigest } from "../../tooling/artifact-digest.mjs";
import { exportSource, writeReceipt } from "../../tooling/sparkle.mjs";
import {
  source,
  checkUpdatePlist,
  frameworkInventory,
  frameworkPath,
  updatePlist,
  updateKeys,
  verifyUpdates,
  embedUpdates,
  readUpdates,
  notice,
} from "../../tooling/sparkle-package.mjs";

// Synthetic archive and executables exercise custody only. They never run.
let root;
let treeSha256;
beforeEach(async () => {
  await fs.mkdir("_output/tmp", { recursive: true });
  root = await fs.mkdtemp(path.resolve("_output/tmp/sparkle-fixture-"));
});
afterEach(() => fs.rm(root, { recursive: true, force: true }));
const digest = (value) => createHash("sha256").update(value).digest("hex");

describe("pinned export", () => {
  it("checks both digests before extraction and refuses a patch with no target", async () => {
    const archive = execFileSync("tar", [
      "-cf",
      "-",
      "tooling/sparkle/source.json",
    ]);
    const patch = Buffer.from(
      "diff --git a/missing b/missing\n--- a/missing\n+++ b/missing\n@@ -1 +1 @@\n-old\n+new\n",
    );
    const pin = { archiveSha256: digest(archive), patchSha256: digest(patch) };
    await expect(
      exportSource(root, Buffer.from("other"), patch, pin),
    ).rejects.toThrow("SPARKLE_ARCHIVE_MISMATCH");
    await expect(
      exportSource(root, archive, Buffer.from("other"), pin),
    ).rejects.toThrow("SPARKLE_PATCH_MISMATCH");
    await expect(exportSource(root, archive, patch, pin)).rejects.toThrow(
      "SPARKLE_PATCH_REFUSED",
    );
  });
});

const feed = {
  feedUrl: "https://example.test/updates.xml",
  publicEdKey: Buffer.alloc(32, 1).toString("base64"),
};
const app = () => path.join(root, "Farol.app");
const configFile = () => path.join(root, "updates.json");
const xml = (body) =>
  '<plist version="1.0"><dict>' + body + "</dict>\n</plist>\n";
const plist = () => path.join(app(), "Contents/Info.plist");
async function candidate() {
  const folder = path.join(root, "Sparkle.framework");
  for (const program of [
    "Sparkle",
    "Autoupdate",
    "Updater.app/Contents/MacOS/Updater",
  ]) {
    const file = path.join(folder, "Versions/B", program);
    await fs.mkdir(path.dirname(file), { recursive: true });
    await fs.writeFile(file, "fixture", { mode: 0o755 });
  }
  await fs.symlink("B", path.join(folder, "Versions/Current"));
  treeSha256 = await treeDigest(folder);
  await writeReceipt(root, treeSha256);
  await fs.writeFile(
    configFile(),
    JSON.stringify({ ...feed, framework: root }),
  );
  const input = await readUpdates(configFile(), { treeSha256 });
  await embedUpdates(app(), input, treeSha256);
  const resources = path.join(app(), "Contents/Resources/app");
  await fs.mkdir(resources, { recursive: true });
  await fs.writeFile(
    path.join(resources, "THIRD_PARTY_NOTICES.txt"),
    await notice(),
  );
  await fs.writeFile(plist(), xml(updatePlist(feed)));
  return { launcher: { nativeToolchain }, updates: input.updates };
}

describe("the update declaration", () => {
  it("admits only a native launcher and passes the Go arguments through", () => {
    expect(() => launcherChoice(["--updates=/file"])).toThrow(
      "UPDATES_NATIVE_LAUNCHER_REQUIRED",
    );
    expect(
      launcherChoice([
        "--launcher=native",
        "--updates=/file",
        "--go-inputs=/go",
      ]),
    ).toEqual({ native: true, updates: "/file", rest: ["--go-inputs=/go"] });
  });
  it("admits an ordinary app with the update settings absent", async () => {
    await fs.mkdir(path.dirname(plist()), { recursive: true });
    await fs.writeFile(plist(), xml(""));
    await verifyUpdates(app(), {}, false);
    await expect(verifyUpdates(app(), {}, true)).rejects.toThrow(
      "SIGNING_UPDATES_REQUIRED",
    );
    await fs.writeFile(plist(), xml(updatePlist(feed)));
    await expect(verifyUpdates(app(), {}, false)).rejects.toThrow(
      "UPDATES_PLIST_MISMATCH",
    );
  });
  it("refuses a different build even with a matching inventory", async () => {
    const manifest = await candidate();
    const folder = path.join(root, "Sparkle.framework");
    await fs.appendFile(path.join(folder, "Versions/B/Sparkle"), "changed");
    await expect(writeReceipt(root, treeSha256)).rejects.toThrow(
      "SPARKLE_BUILD_MISMATCH",
    );
    const files = await frameworkInventory(folder);
    const framework = { ...source, treeSha256, files };
    await fs.writeFile(
      path.join(root, "sparkle.json"),
      JSON.stringify(framework),
    );
    await expect(readUpdates(configFile(), { treeSha256 })).rejects.toThrow(
      "SPARKLE_FRAMEWORK_UNTRUSTED",
    );
    await fs.appendFile(
      path.join(app(), frameworkPath, "Versions/B/Sparkle"),
      "changed",
    );
    manifest.updates.framework = framework;
    await expect(
      verifyUpdates(app(), manifest, false, treeSha256),
    ).rejects.toThrow("SPARKLE_FRAMEWORK_UNTRUSTED");
    manifest.rawUpdates = structuredClone(manifest.updates);
    manifest.rawLauncher = { nativeToolchain };
    await expect(
      verifyUpdates(app(), manifest, true, treeSha256),
    ).rejects.toThrow("SPARKLE_FRAMEWORK_UNTRUSTED");
  });
  it.each([
    "<key>SUFeedURL</key><string>duplicate</string>",
    "<key>SUExtra</key><true/>",
    "<!--hidden-->",
    "<![CDATA[text]]>",
    "<!DOCTYPE plist [<!ELEMENT plist ANY>]>",
    '<!ENTITY setting "SUExtra">',
    "<key>&#83;UExtra</key>",
    '<key name="x">SUExtra</key>',
    "<key>&#x53;UExtra</key>",
  ])("rejects non-template XML %s", (prefix) => {
    expect(() =>
      checkUpdatePlist(xml(prefix + updatePlist(feed)), feed),
    ).toThrow("UPDATES_PLIST_MISMATCH");
  });
  it("requires the settings at the end of the outer dictionary", () => {
    expect(() =>
      checkUpdatePlist(
        xml(updatePlist(feed) + "<key>Other</key><true/>"),
        feed,
      ),
    ).toThrow("UPDATES_PLIST_MISMATCH");
  });
  it("checks every file at packaging and verification", async () => {
    const manifest = await candidate();
    await verifyUpdates(app(), manifest, false, treeSha256);
    const alteredReceipt = structuredClone(manifest);
    alteredReceipt.updates.framework.files["Versions/B/Sparkle"].size++;
    await expect(
      verifyUpdates(app(), alteredReceipt, false, treeSha256),
    ).rejects.toThrow("SPARKLE_FILES_MISMATCH");
    await fs.appendFile(
      path.join(root, "Sparkle.framework/Versions/B/Sparkle"),
      "!",
    );
    await expect(readUpdates(configFile(), { treeSha256 })).rejects.toThrow(
      "SPARKLE_FRAMEWORK_UNTRUSTED",
    );
    const folder = path.join(app(), frameworkPath);
    await fs.writeFile(path.join(folder, "extra"), "!");
    await expect(
      verifyUpdates(app(), manifest, false, treeSha256),
    ).rejects.toThrow("SPARKLE_FRAMEWORK_UNTRUSTED");
    await fs.unlink(path.join(folder, "extra"));
    await fs.appendFile(path.join(folder, "Versions/B/Autoupdate"), "!");
    await expect(
      verifyUpdates(app(), manifest, false, treeSha256),
    ).rejects.toThrow("SPARKLE_FRAMEWORK_UNTRUSTED");
  });
  it("refuses each absent or mistyped setting", async () => {
    const manifest = await candidate();
    for (const [key, value] of Object.entries(updateKeys(feed))) {
      const entry = updatePlist(feed)
        .split("  <key>")
        .find((line) => line.startsWith(key + "</key>"));
      const body = updatePlist(feed).replace("  <key>" + entry, "");
      await fs.writeFile(plist(), xml(body));
      await expect(
        verifyUpdates(app(), manifest, false, treeSha256),
      ).rejects.toThrow("UPDATES_PLIST_MISSING:" + key);
      const changed =
        "<key>" + key + "</key>" + (value === true ? "<false/>" : "<true/>");
      await fs.writeFile(plist(), xml(body + changed));
      await expect(
        verifyUpdates(app(), manifest, false, treeSha256),
      ).rejects.toThrow("UPDATES_PLIST_MISMATCH");
    }
  });
  it.each([
    [{ feedUrl: "http://example.test/feed" }, "UPDATES_FEED_INVALID"],
    [{ feedUrl: "https://me@example.test/feed" }, "UPDATES_FEED_INVALID"],
    [{ feedUrl: "https://example.test/feed?q" }, "UPDATES_FEED_INVALID"],
    [{ publicEdKey: "AAAA" }, "UPDATES_KEY_INVALID"],
    [{ framework: "relative" }, "UPDATES_CONFIG_INVALID"],
    [{ unexpected: true }, "UPDATES_CONFIG_INVALID"],
  ])("refuses invalid configuration %j", async (change, code) => {
    await fs.writeFile(
      configFile(),
      JSON.stringify({ ...feed, framework: root, ...change }),
    );
    await expect(readUpdates(configFile(), { treeSha256 })).rejects.toThrow(
      code,
    );
  });
});
