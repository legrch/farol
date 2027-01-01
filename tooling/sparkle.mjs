import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { writeOwner } from "./owned-scratch.mjs";
import { measureFramework, source } from "./sparkle-package.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));
const digest = (bytes) => createHash("sha256").update(bytes).digest("hex");
function run(cwd, tool, args, code) {
  try {
    return execFileSync(tool, args, {
      cwd,
      maxBuffer: 128 * 1024 * 1024,
      stdio: ["ignore", "pipe", "pipe"],
      env: {
        ...process.env,
        GIT_NO_LAZY_FETCH: "1",
        GIT_NO_REPLACE_OBJECTS: "1",
        GIT_CEILING_DIRECTORIES: path.dirname(cwd),
      },
    });
  } catch (cause) {
    throw new Error(code, { cause });
  }
}

export async function exportSource(directory, archive, patch, pin = source) {
  if (digest(archive) !== pin.archiveSha256)
    throw new Error("SPARKLE_ARCHIVE_MISMATCH");
  if (digest(patch) !== pin.patchSha256)
    throw new Error("SPARKLE_PATCH_MISMATCH");
  const file = path.join(directory, "source.tar");
  await fs.writeFile(file, archive);
  run(directory, "tar", ["-xf", file], "SPARKLE_ARCHIVE_INVALID");
  const patchFile = path.join(directory, "approval.patch");
  await fs.writeFile(patchFile, patch);
  run(
    directory,
    "git",
    ["apply", "--no-index", "--whitespace=nowarn", patchFile],
    "SPARKLE_PATCH_REFUSED",
  );
}

async function configure(directory) {
  // The command-line tools alone use ArgumentParser. Remove their references
  // before Xcode resolves packages, so even an empty cache works offline.
  const project = path.join(directory, "Sparkle.xcodeproj/project.pbxproj");
  const pbx = await fs.readFile(project, "utf8");
  await fs.writeFile(
    project,
    pbx
      .replace(
        /\/\* Begin XCRemoteSwiftPackageReference section \*\/[\s\S]*?\/\* End XCSwiftPackageProductDependency section \*\//u,
        "",
      )
      .replace(/^.*(?:ArgumentParser|swift-argument-parser).*\n/gmu, ""),
  );
  const file = path.join(directory, "Configurations/ConfigCommon.xcconfig");
  const common = await fs.readFile(file, "utf8");
  // These are the nine enabled switches in the pinned common configuration.
  // Leave the two optional installer services set to zero.
  const switches = [
    "SPARKLE_EMBED_INSTALLER_LAUNCHER_XPC_SERVICE",
    "SPARKLE_EMBED_DOWNLOADER_XPC_SERVICE",
    "SPARKLE_BUILD_LEGACY_SUUPDATER",
    "SPARKLE_BUILD_LEGACY_DSA_SUPPORT",
    "SPARKLE_BUILD_LEGACY_DELTA_SUPPORT",
    "SPARKLE_BUILD_BZIP2_DELTA_SUPPORT",
    "SPARKLE_BUILD_PACKAGE_SUPPORT",
    "SPARKLE_BUILD_UI_BITS",
    "SPARKLE_COPY_LOCALIZATIONS",
  ];
  let config = common.replace(
    /^OTHER_SWIFT_FLAGS_COMMON = .*$/mu,
    "OTHER_SWIFT_FLAGS_COMMON =",
  );
  for (const name of switches) {
    if (!common.includes(name + " = 1"))
      throw new Error("SPARKLE_CONFIG_CHANGED:" + name);
    config = config.replace(name + " = 1", name + " = 0");
  }
  await fs.writeFile(file, config);
}

export async function writeReceipt(out, treeSha256 = source.treeSha256) {
  const { files, digest } = await measureFramework(
    path.join(out, "Sparkle.framework"),
  );
  if (digest !== treeSha256)
    throw new Error("SPARKLE_BUILD_MISMATCH:" + digest);
  await fs.writeFile(
    path.join(out, "sparkle.json"),
    JSON.stringify({ ...source, treeSha256, files }, null, 2) + "\n",
  );
}

export async function buildSparkle(clone, out, treeSha256 = source.treeSha256) {
  if (!path.isAbsolute(clone) || !path.isAbsolute(out))
    throw new Error("SPARKLE_ARGUMENT_INVALID");
  const temp = path.join(root, "_output/tmp");
  await fs.mkdir(temp, { recursive: true });
  const directory = await fs.mkdtemp(path.join(temp, "sparkle-"));
  try {
    await writeOwner(directory);
    const git = (...args) => run(clone, "git", args, "SPARKLE_SOURCE_INVALID");
    if (
      git("rev-parse", "refs/tags/" + source.tag + "^{}")
        .toString()
        .trim() !== source.commit
    )
      throw new Error("SPARKLE_TAG_MISMATCH");
    await exportSource(
      directory,
      git("archive", "--format=tar", source.commit),
      await fs.readFile(path.join(root, "tooling/sparkle/approval.patch")),
    );
    const version = run(
      directory,
      "xcodebuild",
      ["-version"],
      "SPARKLE_XCODE_UNAVAILABLE",
    )
      .toString()
      .trim()
      .split(/\s+/u)
      .at(-1);
    if (version !== source.xcodeBuild)
      throw new Error("SPARKLE_XCODE_MISMATCH");
    await configure(directory);
    run(
      directory,
      "xcodebuild",
      [
        "-project",
        "Sparkle.xcodeproj",
        "-scheme",
        "Sparkle",
        "-configuration",
        "Release",
        "-derivedDataPath",
        path.join(directory, "derived"),
        "-disableAutomaticPackageResolution",
        "-skipPackageUpdates",
        "ARCHS=arm64",
        "ONLY_ACTIVE_ARCH=NO",
        "CODE_SIGNING_ALLOWED=NO",
        "GCC_GENERATE_DEBUGGING_SYMBOLS=NO",
        "OTHER_LDFLAGS=$(inherited) -Wl,-reproducible",
        "build",
      ],
      "SPARKLE_BUILD_FAILED",
    );
    const framework = path.join(
      directory,
      "derived/Build/Products/Release/Sparkle.framework",
    );
    for (const name of ["Headers", "PrivateHeaders", "Modules"]) {
      for (const folder of [framework, path.join(framework, "Versions/B")])
        await fs.rm(path.join(folder, name), { recursive: true, force: true });
    }
    // With localization disabled, Xcode places the two compiled nibs directly
    // under Resources. Upstream's strip phase looks only in Base.lproj.
    for (const nib of ["SUUpdateAlert.nib", "SUUpdatePermissionPrompt.nib"]) {
      await fs.rm(path.join(framework, "Versions/B/Resources", nib), {
        force: true,
        recursive: true,
      });
    }
    await fs.mkdir(out);
    try {
      const target = path.join(out, "Sparkle.framework");
      await fs.cp(framework, target, {
        recursive: true,
        verbatimSymlinks: true,
      });
      await writeReceipt(out, treeSha256);
    } catch (error) {
      await fs.rm(out, { recursive: true, force: true });
      throw error;
    }
  } finally {
    await fs.rm(directory, { recursive: true, force: true });
  }
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  try {
    const args = process.argv.slice(2);
    if (args.length !== 2) throw new Error("SPARKLE_ARGUMENT_INVALID");
    await buildSparkle(
      args.find((a) => a.startsWith("--source="))?.slice(9) ?? "",
      args.find((a) => a.startsWith("--out="))?.slice(6) ?? "",
    );
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
