// The public core gate owns these protocol files and every default Go package.
// Root composition delegates them here instead of executing them twice.
export const coreProtocolFiles = Object.freeze([
  "tests/contract/desktop-wire.test.ts",
  "tests/architecture/go-architecture.test.ts",
  "tests/architecture/ts-architecture.test.ts",
]);

// The one list of the parts of the core gate. A pull request runs each part on
// its own machine; without a part `task test:core` runs every step over every
// package. Each step belongs to exactly one part, except the root race run:
// the parts divide its packages by directory, and the one part with
// `packages: null` takes every package the others do not name, a new one
// included.
export const dividedStep = "root-go-race";

// How long one package of the root module may take. The engine package alone
// takes ten minutes when nothing divides it, which is what Go allows by itself.
export const goRaceTimeout = "-timeout=20m";

// The engine package starts and kills hundreds of real engines, too much for
// one machine. Two parts share it: `lasting` runs the tests named here and `engine`
// every other one, a new one included.
export const lastingEngineTests = Object.freeze([
  "TestAWriterKilledAtAnyChangeIsRecovered",
  "TestAnEngineKeepsNothingOpenForWhatItWasAsked",
  "TestMoreChangesOfTheFoldersThanTheStopJournalHolds",
  "TestOneFailedFileStepOfASettingsFlow",
  "TestTheLimitOfStartsRefusesAndLeavesNothingUnknown",
]);
const lasting = `^(${lastingEngineTests.join("|")})$`;

export const coreParts = Object.freeze({
  computer: Object.freeze({
    steps: Object.freeze([]),
    packages: Object.freeze(["apps/engine/modules/computer"]),
  }),
  modules: Object.freeze({
    steps: Object.freeze([]),
    packages: Object.freeze([
      "apps/engine/modules/chat",
      "apps/engine/modules/release",
      "apps/engine/modules/task",
    ]),
  }),
  engine: Object.freeze({
    steps: Object.freeze([]),
    packages: Object.freeze(["tests/engine"]),
    tests: Object.freeze({ skip: lasting }),
  }),
  lasting: Object.freeze({
    steps: Object.freeze([]),
    packages: Object.freeze(["tests/engine"]),
    tests: Object.freeze({ run: lasting }),
  }),
  rest: Object.freeze({
    steps: Object.freeze([
      "generated-wire",
      "go-imports",
      "ts-architecture",
      "root-go-vet",
      "ingress-native",
      "nested-go-race",
      "nested-go-vet",
      "nested-go-absent",
      "protocol",
      "desktop-types",
      "all-types",
    ]),
    packages: null,
  }),
});

const rootModule = "github.com/legrch/farol";
const under = (directory, prefix) =>
  directory === prefix || directory.startsWith(prefix + "/");

/** The part that runs each step; refuses a step of no part or of two. */
export function assignCoreSteps(ids, parts = coreParts) {
  return new Map(
    ids
      .filter((id) => id !== dividedStep)
      .map((id) => {
        const owners = Object.keys(parts).filter((name) =>
          parts[name].steps.includes(id),
        );
        if (owners.length !== 1)
          throw Error(`CORE_STEP_NOT_IN_ONE_PART:${id}:${owners.join(",")}`);
        return [id, owners[0]];
      }),
  );
}

// Two parts share a package when one runs just the tests that the other skips.
const shareTests = (sharing) => {
  const run = sharing.flatMap(({ tests }) => tests?.run ?? []);
  const skip = sharing.flatMap(({ tests }) => tests?.skip ?? []);
  return (
    sharing.length === 2 &&
    run.length === 1 &&
    skip.length === 1 &&
    run[0] === skip[0]
  );
};

/**
 * The packages of the root module, divided over the parts: each in exactly one,
 * or in two of which one skips just the tests that the other runs, and no part
 * without one, because `go test` without a package tests only the current
 * directory.
 */
export function divideCorePackages(packages, parts = coreParts) {
  const names = Object.keys(parts);
  const rest = names.filter((name) => parts[name].packages === null);
  if (rest.length !== 1) throw Error("CORE_REST_PART_NOT_ONE");
  const divided = Object.fromEntries(names.map((name) => [name, []]));
  for (const entry of packages) {
    if (!under(entry, rootModule)) throw Error("CORE_PACKAGE_FOREIGN:" + entry);
    const directory = entry.slice(rootModule.length + 1);
    const owners = names.filter((name) =>
      parts[name].packages?.some((prefix) => under(directory, prefix)),
    );
    if (owners.length > 1 && !shareTests(owners.map((name) => parts[name])))
      throw Error(`CORE_PACKAGE_IN_TWO_PARTS:${entry}:${owners.join(",")}`);
    if (owners.length === 1 && parts[owners[0]].tests)
      throw Error("CORE_TESTS_NOT_DIVIDED:" + entry);
    for (const name of owners.length ? owners : rest) divided[name].push(entry);
  }
  for (const name of names)
    if (!divided[name].length)
      throw Error("CORE_PART_WITHOUT_PACKAGES:" + name);
  return divided;
}

/**
 * The steps of one part, in the order of the whole gate, with the root race run
 * narrowed from `./...` to the part's own packages.
 */
export function corePartSteps(steps, part, listPackages) {
  if (!Object.hasOwn(coreParts, part)) throw Error("CORE_PART_UNKNOWN:" + part);
  const owners = assignCoreSteps(steps.map((step) => step.id));
  const own = divideCorePackages(listPackages())[part];
  const tests = Object.entries(coreParts[part].tests ?? {}).map(
    ([flag, pattern]) => `-${flag}=${pattern}`,
  );
  return steps
    .filter((step) => step.id === dividedStep || owners.get(step.id) === part)
    .map((step) => {
      if (step.id !== dividedStep) return step;
      if (step.args.at(-1) !== "./...") throw Error("CORE_RACE_STEP_CHANGED");
      return { ...step, args: [...step.args.slice(0, -1), ...tests, ...own] };
    });
}

export function coreTestSteps({ nested, node, go }) {
  return [
    {
      id: "generated-wire",
      executable: node,
      args: ["tooling/generate-desktop-wire.mjs", "--check"],
    },
    {
      id: "go-imports",
      executable: node,
      args: ["tooling/check-go-architecture.mjs"],
    },
    // The TypeScript import boundary plus its ADR-0002 report-mode switch.
    {
      id: "ts-architecture",
      executable: node,
      args: ["tooling/check-architecture.mjs"],
    },
    // Bound test-binary concurrency independently of the runner's CPU count.
    // Native filesystem checks retain their real operation deadlines under race.
    {
      id: "root-go-race",
      executable: go,
      args: ["test", "-p=2", "-race", goRaceTimeout, "./..."],
    },
    { id: "root-go-vet", executable: go, args: ["vet", "./..."] },
    {
      id: "ingress-native",
      executable: node,
      args: ["tooling/check-ingress-native.mjs"],
    },
    ...(nested
      ? [
          {
            id: "nested-go-race",
            executable: go,
            args: ["test", "-p=2", "-race", "./..."],
            cwd: "resources/native/go",
          },
          {
            id: "nested-go-vet",
            executable: go,
            args: ["vet", "./..."],
            cwd: "resources/native/go",
          },
        ]
      : [
          {
            id: "nested-go-absent",
            message: "Nested release Go module absent from this accepted base.",
          },
        ]),
    {
      id: "protocol",
      executable: node,
      args: ["node_modules/vitest/vitest.mjs", "run", ...coreProtocolFiles],
    },
    {
      id: "desktop-types",
      executable: node,
      args: [
        "node_modules/typescript/bin/tsc",
        "--noEmit",
        "--project",
        "tooling/tsconfig.desktop-core.json",
      ],
    },
    {
      id: "all-types",
      executable: node,
      args: ["node_modules/typescript/bin/tsc", "--noEmit"],
    },
  ];
}
