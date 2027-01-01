import { execFileSync } from "node:child_process";
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import {
  updatePlist,
  checkFramework,
} from "../../../tooling/sparkle-package.mjs";
import {
  INNER_COMPONENTS,
  LAUNCHER,
  RUNTIME,
  frameworkPath,
} from "../../../tooling/signing-policy.mjs";
import { identifier } from "./cases.mjs";

export const repo = path.resolve(import.meta.dirname, "../../..");
export function run(command, ...args) {
  return execFileSync(command, args, {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: 15000,
  }).trim();
}
function sign(file, id) {
  run("codesign", "-f", "-s", "-", "-i", id, file);
}
export function verify(app) {
  run("codesign", "--verify", "--deep", "--strict", app);
}

function info(executable, id, version, build, extra = "") {
  return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>${executable}</string>
<key>CFBundleName</key><string>${executable}</string>
<key>CFBundleIdentifier</key><string>${id}</string>
<key>CFBundleVersion</key><string>${build}</string>
<key>CFBundleShortVersionString</key><string>${version}</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
${extra}</dict></plist>
`;
}

export async function build(root, framework, publicEdKey) {
  const folder = path.join(framework, "Sparkle.framework");
  const receipt = JSON.parse(
    readFileSync(path.join(framework, "sparkle.json"), "utf8"),
  );
  await checkFramework(folder, {
    feedUrl: "https://example.org/appcast.xml",
    publicEdKey,
    framework: receipt,
  });
  execFileSync(
    "go",
    [
      "build",
      "-buildvcs=false",
      "-o",
      path.join(root, "Farol"),
      "./apps/engine/cmd/launcher",
    ],
    {
      cwd: repo,
      env: { ...process.env, CGO_ENABLED: "1" },
      timeout: 90000,
      stdio: "inherit",
    },
  );
  const source = path.join(import.meta.dirname, "desktop.c");
  run(
    "clang",
    source,
    "-DQUIT",
    "-framework",
    "ApplicationServices",
    "-o",
    path.join(root, "quit"),
  );
  run(
    "clang",
    path.join(import.meta.dirname, "status.m"),
    "-fobjc-arc",
    "-framework",
    "Foundation",
    "-o",
    path.join(root, "status"),
  );
  run("clang", source, "-DBACKEND", "-o", path.join(root, "farol-backend"));
  for (const [version, build] of [
    ["1.0.0", 100],
    ["1.0.1", 101],
  ]) {
    const app = path.join(root, String(build), "Farol.app");
    const runtime = path.join(app, RUNTIME);
    for (const dir of [
      "Contents/MacOS",
      "Contents/Resources/app",
      RUNTIME + "/Contents/MacOS",
      RUNTIME + "/Contents/Resources",
    ])
      mkdirSync(path.join(app, dir), { recursive: true });
    copyFileSync(path.join(root, "Farol"), path.join(app, LAUNCHER));
    const backend = path.join(app, "Contents/Resources/app/farol-backend");
    copyFileSync(path.join(root, "farol-backend"), backend);
    sign(backend, identifier + ".backend");
    writeFileSync(
      path.join(runtime, "Contents/Info.plist"),
      info("Electron", identifier + ".runtime", version, build),
    );
    run(
      "clang",
      source,
      `-DVERSION="${version}"`,
      "-o",
      path.join(runtime, "Contents/MacOS/Electron"),
    );
    sign(runtime, identifier + ".runtime");
    run("ditto", folder, path.join(app, frameworkPath));
    for (const part of INNER_COMPONENTS.filter(
      (part) => part.role === "sparkle-code",
    ))
      sign(path.join(app, part.path), part.identifier);
  }
}

export function pack(root, dir, feedUrl, publicEdKey, id) {
  const app = path.join(dir, "Farol.app");
  for (const [version, build] of [
    ["1.0.0", 100],
    ["1.0.1", 101],
  ]) {
    const target = build === 100 ? app : path.join(dir, "offer/Farol.app");
    run("ditto", path.join(root, String(build), "Farol.app"), target);
    const extra =
      updatePlist({ feedUrl, publicEdKey }) +
      "<key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>\n";
    writeFileSync(
      path.join(target, "Contents/Info.plist"),
      info("Farol", id, version, build, extra),
    );
    sign(target, id);
    verify(target);
  }
  const zip = path.join(dir, "Farol.zip");
  run(
    "ditto",
    "-c",
    "-k",
    "--keepParent",
    path.join(dir, "offer/Farol.app"),
    zip,
  );
  return readFileSync(zip);
}

export function version(app) {
  const plist = path.join(app, "Contents/Info.plist");
  return ["CFBundleShortVersionString", "CFBundleVersion"]
    .map((key) => run("/usr/libexec/PlistBuddy", "-c", "Print :" + key, plist))
    .join("/");
}
