// The Darwin part of the core gate (`task test:core:native`). `--plan` prints the
// selection without running it.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";
import {
  nativeCoreSteps,
  planNativeCore,
  renderNativePlan,
} from "./core-native-plan.mjs";

// The hosted runners: macos-26 is arm64, ubuntu-24.04 is amd64. Both build with
// cgo, which `-race` needs and a cross listing would otherwise switch off.
const PLATFORMS = {
  darwin: { GOOS: "darwin", GOARCH: "arm64", CGO_ENABLED: "1" },
  linux: { GOOS: "linux", GOARCH: "amd64", CGO_ENABLED: "1" },
};

// The names `./...` never enters, plus installed npm packages.
const ignored = (name) =>
  /^[._]|^(?:testdata|vendor|node_modules)$/u.test(name);

function listPackages(base, platform, go) {
  const output = execFileSync(go, ["list", "-race", "-json", "./..."], {
    cwd: base,
    env: { ...process.env, ...PLATFORMS[platform] },
    encoding: "utf8",
    maxBuffer: 256 * 1024 * 1024,
    stdio: ["ignore", "pipe", "inherit"],
  });
  // `go list -json` prints one object after another, each closed at column 0.
  return JSON.parse("[" + output.trim().replace(/^\}\n\{/gmu, "},\n{") + "]")
    .map((pkg) => ({
      ...pkg,
      Rel: path.relative(base, fs.realpathSync(pkg.Dir)) || ".",
    }))
    .filter((pkg) => !pkg.Rel.split("/").includes("node_modules"));
}

function sourceDirectories(root) {
  const found = [];
  const visit = (rel) => {
    const entries = fs.readdirSync(path.join(root, rel), {
      withFileTypes: true,
    });
    if (rel !== "." && entries.some((entry) => entry.name === "go.mod")) {
      // A module nobody lists would be tested on neither platform.
      throw Error("CORE_NATIVE_MODULE_UNKNOWN:" + rel);
    }
    if (entries.some((e) => e.isFile() && /^[^._].*\.go$/u.test(e.name)))
      found.push(rel);
    for (const entry of entries)
      if (entry.isDirectory() && !ignored(entry.name))
        visit(path.join(rel, entry.name));
  };
  visit(".");
  return found;
}

export function discoverNativeCore(directory, { go = "go" } = {}) {
  const root = fs.realpathSync(directory);
  return {
    modules: [
      {
        dir: ".",
        darwin: listPackages(root, "darwin", go),
        linux: listPackages(root, "linux", go),
        sources: sourceDirectories(root),
      },
    ],
    read: (dir, rel, file) =>
      fs.readFileSync(path.join(root, dir, rel, file), "utf8"),
  };
}

function main(args) {
  const plan = planNativeCore(discoverNativeCore(process.cwd()));
  process.stdout.write(renderNativePlan(plan) + "\n");
  if (args.includes("--plan")) return;
  const steps = nativeCoreSteps(plan, { node: process.execPath, go: "go" });
  for (const step of steps)
    execFileSync(step.executable, step.args, {
      cwd: process.cwd(),
      stdio: "inherit",
    });
  process.stdout.write(
    JSON.stringify({
      schema: "farol-core-native-completion/1",
      completedSteps: steps.map((step) => step.id),
    }) + "\n",
  );
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href)
  main(process.argv.slice(2));
