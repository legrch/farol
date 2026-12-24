// A focused Vitest run on Linux: `node tooling/focus-vitest.mjs <vitest
// filters and flags>`. It takes Vitest's own arguments and leaves out what the
// portable scope leaves out, from the same list (cloud-test-prerequisites.mjs),
// and prints it. So a focused run is not red for a test that needs macOS. The
// portable scope and the Mac job do not use this file.
import { spawnSync } from "node:child_process";
import path from "node:path";
import { pathToFileURL } from "node:url";
import {
  cloudDeferredFiles,
  cloudMixedFiles,
  cloudPattern,
} from "./cloud-test-prerequisites.mjs";
import { discoverTests } from "./test-scopes.mjs";
import { classifyTests } from "./test-scope-plan.mjs";

const rendererConfig = "vitest.renderer.config.ts";
// Flags whose value is the next argument.
const valued = new Set([
  "-t",
  "--testNamePattern",
  "-c",
  "--config",
  "--project",
  "--reporter",
  "--retry",
  "--bail",
  "--pool",
  "--shard",
  "--maxWorkers",
  "--testTimeout",
  "--hookTimeout",
  "--exclude",
]);

export function parseFocusArgs(args) {
  const filters = [];
  const flags = [];
  let config = null;
  let pattern = null;
  for (let index = 0; index < args.length; index++) {
    const argument = args[index];
    if (!argument.startsWith("-")) {
      filters.push(argument);
      continue;
    }
    const equals = argument.indexOf("=");
    const name = equals < 0 ? argument : argument.slice(0, equals);
    let value = equals < 0 ? null : argument.slice(equals + 1);
    if (value === null && valued.has(name)) {
      value = args[++index];
      if (value === undefined)
        throw Error("FOCUS_VITEST_VALUE_MISSING:" + name);
    }
    if (name === "-t" || name === "--testNamePattern") pattern = value;
    else if (name === "-c" || name === "--config") config = value;
    else if (value === null) flags.push(name);
    else flags.push(`${name}=${value}`);
  }
  return { filters, flags, config, pattern };
}

// Vitest's own rule for a file argument: a part of the path, in any case.
const matches = (file, filter) => {
  const relative =
    path.relative(".", filter) + (filter.endsWith("/") ? "/" : "");
  const low = file.toLocaleLowerCase();
  return (
    low.includes(filter.toLocaleLowerCase()) ||
    low.includes(relative.toLocaleLowerCase())
  );
};

// The list's pattern, narrowed further by the pattern the caller gave.
export const narrowPattern = (listed, given) =>
  given === null ? listed : `^(?=.*(?:${given}))` + listed.replace(/^\^/u, "");

/**
 * The Vitest runs of a focused selection, and what they leave out. `files` is
 * the discovered test inventory.
 */
export function focusRuns(args, files) {
  const { filters, flags, config, pattern } = parseFocusArgs(args);
  const classified = classifyTests(files);
  const node = {
    config,
    files: [...classified.nodeUnit, ...classified.integration],
  };
  const renderer = { config: rendererConfig, files: classified.renderer };
  // A named configuration is one of the two groups.
  const groups =
    config === null
      ? [node, renderer]
      : [config === rendererConfig ? renderer : node];
  const deferred = new Map(cloudDeferredFiles.map((e) => [e.file, e]));
  const mixed = new Map(cloudMixedFiles.map((e) => [e.file, e]));
  const given = pattern === null ? [] : ["--testNamePattern", pattern];
  const runs = [];
  const left = [];
  let matched = 0;
  for (const group of groups) {
    const selected = group.files.filter(
      (file) =>
        !filters.length || filters.some((filter) => matches(file, filter)),
    );
    matched += selected.length;
    const configured = group.config ? ["--config", group.config] : [];
    const apart = selected.filter((f) => deferred.has(f) || mixed.has(f));
    const ordinary = selected.filter((f) => !apart.includes(f));
    if (ordinary.length)
      runs.push({
        files: ordinary,
        args: [
          "run",
          ...configured,
          ...flags,
          ...given,
          ...filters,
          ...apart.flatMap((file) => ["--exclude", file]),
        ],
      });
    for (const file of apart) {
      if (deferred.has(file)) {
        left.push({ file, why: deferred.get(file).prerequisite });
        continue;
      }
      const entry = mixed.get(file);
      left.push({
        file,
        why: entry.prerequisite,
        ...(entry.includedSuite
          ? { only: entry.includedSuite }
          : { tests: entry.excludedTests }),
      });
      runs.push({
        files: [file],
        args: [
          "run",
          ...configured,
          ...flags,
          "--testNamePattern",
          narrowPattern(cloudPattern(entry), pattern),
          file,
        ],
      });
    }
  }
  // Nothing matches: Vitest says so itself and fails.
  if (!matched) runs.push({ files: [], args: ["run", ...args] });
  return { runs, left };
}

export function describeLeftOut(left) {
  return left.map(({ file, why, tests, only }) => {
    const what = tests
      ? `${file}: the cases ${tests.map((name) => JSON.stringify(name)).join(", ")}`
      : only
        ? `${file}: all but the suite ${JSON.stringify(only)}`
        : file;
    return `left out on Linux: ${what} (${why})`;
  });
}

function main(args) {
  const { runs, left } = focusRuns(args, discoverTests());
  for (const line of describeLeftOut(left)) process.stdout.write(line + "\n");
  // A green run that ran nothing would be taken for a pass.
  if (!runs.length) {
    process.stderr.write("FOCUS_VITEST_NOTHING_TO_RUN_ON_LINUX\n");
    return 1;
  }
  let status = 0;
  for (const run of runs) {
    const child = spawnSync(
      process.execPath,
      ["node_modules/vitest/vitest.mjs", ...run.args],
      { stdio: "inherit" },
    );
    if (child.status !== 0) status = 1;
    if (child.signal) break;
  }
  return status;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href)
  process.exitCode = main(process.argv.slice(2));
