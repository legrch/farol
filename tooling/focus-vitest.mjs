// A focused Vitest run on Linux: `node tooling/focus-vitest.mjs <vitest
// filters and flags>`. It takes Vitest's own arguments and leaves out what the
// portable scope leaves out, from the same list (cloud-test-prerequisites.mjs),
// and prints it. So a focused run is not red for a test that needs macOS. The
// portable scope and the Mac job do not use this file.
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import {
  cloudDeferredFiles,
  cloudMixedFiles,
  cloudPattern,
} from "./cloud-test-prerequisites.mjs";
import { discoverTests } from "./test-scopes.mjs";
import { classifyTests } from "./test-scope-plan.mjs";

const countReporter = fileURLToPath(
  new URL("focus-count.mjs", import.meta.url),
);
const rendererConfig = "vitest.renderer.config.ts";
// Flags that always take a value, which may be the next argument.
const valued = new Set([
  "-t",
  "-c",
  "-p",
  "-r",
  "--root",
  "--config",
  "--testNamePattern",
  "--dir",
  "--reporter",
  "--outputFile",
  "--mode",
  "--browser",
  "--pool",
  "--execArgv",
  "--vmMemoryLimit",
  "--maxWorkers",
  "--environment",
  "--shard",
  "--testTimeout",
  "--hookTimeout",
  "--bail",
  "--retry",
  "--repeats",
  "--diff",
  "--exclude",
  "--project",
  "--slowTestThreshold",
  "--teardownTimeout",
  "--maxConcurrency",
  "--fsModuleCachePath",
  "--attachmentsDir",
  "--configLoader",
  "--tagsFilter",
]);
// Vitest takes `--max-workers` for `--maxWorkers`.
const camelCase = (name) =>
  name.replace(
    /([a-z])-([a-z])/gu,
    (_, end, start) => end + start.toUpperCase(),
  );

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
    const name = camelCase(equals < 0 ? argument : argument.slice(0, equals));
    let value = equals < 0 ? null : argument.slice(equals + 1);
    if (value === null && valued.has(name)) {
      value = args[++index];
      if (value === undefined)
        throw Error("FOCUS_VITEST_VALUE_MISSING:" + name);
    }
    // Whether the next word is this flag's value or a filter is not known here.
    if (value === null && args[index + 1]?.startsWith("-") === false)
      throw Error(
        `FOCUS_VITEST_VALUE_UNCLEAR:${argument}: write ${argument}=<value>, or put the filters before the flags`,
      );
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
 * the discovered test inventory. The filters stand right after `run`, where no
 * flag can take one for its value.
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
          ...filters,
          ...configured,
          ...flags,
          ...given,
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
          file,
          ...configured,
          ...flags,
          "--testNamePattern",
          narrowPattern(cloudPattern(entry), pattern),
        ],
      });
    }
  }
  // Each run would write over the report of the one before it.
  if (runs.length > 1 && flags.some((flag) => /^--outputFile\b/u.test(flag)))
    throw Error(
      "FOCUS_VITEST_OUTPUT_FILE_SHARED: the selection takes several runs; name fewer files",
    );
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

// Naming a reporter turns off Vitest's own choice, so that is named with it.
const reporters = (args) => [
  ...(args.some((argument) => argument.startsWith("--reporter="))
    ? []
    : [
        "--reporter=default",
        ...(process.env.GITHUB_ACTIONS === "true"
          ? ["--reporter=github-actions"]
          : []),
      ]),
  "--reporter=" + countReporter,
];

// How many cases a run executed; a run that wrote no count proves none.
function executedCases(file) {
  try {
    return Number(readFileSync(file, "utf8"));
  } catch {
    return 0;
  }
}

function main(args) {
  const { runs, left } = focusRuns(args, discoverTests());
  for (const line of describeLeftOut(left)) process.stdout.write(line + "\n");
  const counts = mkdtempSync(path.join(os.tmpdir(), "farol-focus-"));
  let status = 0;
  let executed = 0;
  try {
    for (const [index, run] of runs.entries()) {
      const count = path.join(counts, String(index));
      const child = spawnSync(
        process.execPath,
        ["node_modules/vitest/vitest.mjs", ...run.args, ...reporters(run.args)],
        {
          stdio: "inherit",
          env: { ...process.env, FOCUS_VITEST_COUNT: count },
        },
      );
      executed += executedCases(count);
      if (child.status !== 0) status = 1;
      if (child.signal) break;
    }
  } finally {
    rmSync(counts, { recursive: true, force: true });
  }
  // A green run that ran nothing would be taken for a pass.
  if (status === 0 && executed === 0) {
    process.stderr.write("FOCUS_VITEST_NOTHING_TO_RUN_ON_LINUX\n");
    return 1;
  }
  return status;
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href)
  process.exitCode = main(process.argv.slice(2));
