import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { BRAND_RESOURCES } from "./brand-contract.mjs";
import { TUNNEL_CLIENT_ENTRIES } from "../apps/desktop/computer/connector/command/client.ts";

// What every package generation carries.
const COMMON_BUILD_ENTRIES = [
  "Geist-OFL.txt",
  "Geist-Variable.woff2",
  "GeistMono-Variable.woff2",
  "build-identity.json",
  "computer-safe-open.py",
  "input-manifest.json",
  "main.cjs",
  "preload.cjs",
  "resource-manifest.json",
  "shell.css",
  "shell.html",
  "shell.js",
];

// A schema 5 package also carries the JavaScript tool server of its time.
export const LEGACY_BUILD_ENTRIES = Object.freeze(
  [...COMMON_BUILD_ENTRIES, "computer-mcp.cjs"].sort(),
);

// The window's style sheets in the order the build joins them into shell.css.
// The order is the cascade: a later sheet wins a tie.
export const WINDOW_STYLE_SHEETS = Object.freeze([
  "apps/desktop/renderer/kit/base.css",
  "apps/desktop/renderer/shell/sidebar.css",
  "apps/desktop/renderer/kit/overlay.css",
  "apps/desktop/renderer/kit/notice.css",
  "apps/desktop/renderer/shell/shell.css",
  "apps/desktop/renderer/navigation/placeholder.css",
  "apps/desktop/renderer/pages/setup/overview.css",
  "apps/desktop/renderer/task/list.css",
  "apps/desktop/renderer/kit/group.css",
  "apps/desktop/renderer/kit/controls.css",
  "apps/desktop/renderer/pages/settings/appearance.css",
  "apps/desktop/renderer/pages/homepage/home.css",
  "apps/desktop/renderer/computer/connection/connection.css",
  "apps/desktop/renderer/kit/page.css",
  "apps/desktop/renderer/pages/setup/setup.css",
  "apps/desktop/renderer/chat/archive/archive.css",
  "apps/desktop/renderer/computer/activity/activity.css",
  "apps/desktop/renderer/computer/folder/folder.css",
  "apps/desktop/renderer/computer/check/check.css",
]);

export const BUILD_ENTRIES = Object.freeze(
  [
    ...COMMON_BUILD_ENTRIES,
    ...TUNNEL_CLIENT_ENTRIES,
    ...BRAND_RESOURCES.map((resource) => resource.output),
  ].sort(),
);

// A schema 6 package, branded and without the Go core, keeps the set of its
// time: the JavaScript tool server, the tunnel client and the brand resources.
export const BRANDED_BUILD_ENTRIES = Object.freeze(
  [
    ...LEGACY_BUILD_ENTRIES,
    ...TUNNEL_CLIENT_ENTRIES,
    ...BRAND_RESOURCES.map((resource) => resource.output),
  ].sort(),
);

const CAPABILITY_BOUNDARY_ENTRIES = Object.freeze([
  "main.cjs",
  "preload.cjs",
  "shell.js",
]);
const FORBIDDEN_INTEGRATION_TOKENS = Object.freeze([
  "setLoginItemSettings",
  "setAsDefaultProtocolClient",
  "autoUpdater",
  "registerSchemesAsPrivileged",
  "codex-chatgpt-web",
  "synthetic://workspace/status",
  // The Linux stand-in for the macOS lock (apps/desktop/host/lock/linux.ts) is for
  // tests and development builds, never for the application.
  "FAROL_LINUX_LOCK",
]);

async function digestFile(file) {
  const stat = await fs.lstat(file);
  if (!stat.isFile() || stat.isSymbolicLink()) {
    throw new Error(`BUILD_ENTRY_TYPE_INVALID:${path.basename(file)}`);
  }
  return createHash("sha256")
    .update(await fs.readFile(file))
    .digest("hex");
}

export async function snapshotBuildEntries(root, entries = BUILD_ENTRIES) {
  return Object.fromEntries(
    await Promise.all(
      entries.map(async (entry) => [
        entry,
        await digestFile(path.join(root, entry)),
      ]),
    ),
  );
}

export async function verifyBuildEntries(
  root,
  expected,
  entries = BUILD_ENTRIES,
) {
  if (
    expected === null ||
    typeof expected !== "object" ||
    Array.isArray(expected)
  ) {
    throw new Error("BUILD_ENTRY_SET_INVALID");
  }
  const keys = Object.keys(expected).sort();
  if (
    keys.length !== entries.length ||
    !keys.every((entry, index) => entry === [...entries].sort()[index])
  ) {
    throw new Error("BUILD_ENTRY_SET_INVALID");
  }
  for (const entry of entries) {
    const claimed = expected[entry];
    if (!/^[a-f0-9]{64}$/u.test(claimed ?? "")) {
      throw new Error(`BUILD_ENTRY_DIGEST_INVALID:${entry}`);
    }
    if ((await digestFile(path.join(root, entry))) !== claimed) {
      throw new Error(`BUILD_ENTRY_DIGEST_MISMATCH:${entry}`);
    }
  }
}

export async function verifyAbsentIntegrations(root) {
  for (const entry of CAPABILITY_BOUNDARY_ENTRIES) {
    const source = await fs.readFile(path.join(root, entry), "utf8");
    for (const token of FORBIDDEN_INTEGRATION_TOKENS) {
      if (source.includes(token)) {
        throw new Error(`BUILD_FORBIDDEN_INTEGRATION:${entry}:${token}`);
      }
    }
  }
}

// The build ledger of every source and dependency input, retained as the exact
// bytes whose SHA-256 the build manifest records as inputLedgerSha256.  A
// label that nothing can recompute is not evidence of which inputs were built.
export async function verifyInputManifest(directory, manifest) {
  let bytes;
  try {
    bytes = await fs.readFile(path.join(directory, "input-manifest.json"));
  } catch {
    throw new Error("BUILD_INPUT_MANIFEST_MISSING");
  }
  if (
    createHash("sha256").update(bytes).digest("hex") !==
    manifest.inputLedgerSha256
  ) {
    throw new Error("BUILD_INPUT_MANIFEST_DIGEST_MISMATCH");
  }
  let ledger;
  try {
    ledger = JSON.parse(bytes.toString("utf8"));
  } catch {
    throw new Error("BUILD_INPUT_MANIFEST_INVALID");
  }
  if (!Array.isArray(ledger)) throw new Error("BUILD_INPUT_MANIFEST_INVALID");
  let sources = 0;
  let dependencies = 0;
  let previous = null;
  for (const entry of ledger) {
    if (
      entry === null ||
      typeof entry !== "object" ||
      typeof entry.path !== "string" ||
      !/^[a-f0-9]{64}$/u.test(entry.sha256 ?? "") ||
      (previous !== null && entry.path <= previous)
    ) {
      throw new Error("BUILD_INPUT_MANIFEST_INVALID");
    }
    previous = entry.path;
    if (entry.kind === "source") {
      sources += 1;
      if (manifest.inputExact === true && entry.exact !== true) {
        throw new Error("BUILD_INPUT_MANIFEST_NOT_EXACT");
      }
    } else if (entry.kind === "dependency") {
      dependencies += 1;
    } else {
      throw new Error("BUILD_INPUT_MANIFEST_INVALID");
    }
  }
  if (
    sources !== manifest.sourceInputCount ||
    dependencies !== manifest.dependencyInputCount
  ) {
    throw new Error("BUILD_INPUT_MANIFEST_COUNT_MISMATCH");
  }
  return ledger;
}
