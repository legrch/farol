// The parts of the core gate must add up to the whole gate. The plan lists them
// (tooling/core-test-plan.mjs); here the real packages of `go list` are divided
// and the real entry point is run over recording stand-ins for its tools.
import { execFileSync, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import {
  assignCoreSteps,
  corePartSteps,
  coreParts,
  coreProtocolFiles,
  coreTestSteps,
  dividedStep,
  divideCorePackages,
  lastingEngineTests,
} from "../../tooling/core-test-plan.mjs";

const TIMEOUT = 300_000;
const parts = Object.keys(coreParts);
const root = "github.com/legrch/farol";
const engine = `${root}/tests/engine`;
const whole = (nested) => coreTestSteps({ nested, node: "node", go: "go" });
const stepIds = [
  ...new Set([...whole(true), ...whole(false)].map((step) => step.id)),
];

let packages;
beforeAll(() => {
  // The platform of the pull request jobs, whatever this test runs on.
  packages = execFileSync("go", ["list", "-race", "./..."], {
    encoding: "utf8",
    maxBuffer: 16 * 1024 * 1024,
    env: { ...process.env, GOOS: "linux", GOARCH: "amd64", CGO_ENABLED: "1" },
  })
    .split("\n")
    .filter(Boolean);
}, TIMEOUT);

describe("the parts of the core gate", () => {
  it("names every step of the gate in exactly one part, and no other", () => {
    for (const nested of [true, false]) {
      const ids = whole(nested).map((step) => step.id);
      expect([...assignCoreSteps(ids).keys()]).toEqual(
        ids.filter((id) => id !== dividedStep),
      );
    }
    const listed = parts.flatMap((part) => coreParts[part].steps);
    expect([...listed].sort()).toEqual(
      stepIds.filter((id) => id !== dividedStep).sort(),
    );
    expect(stepIds).toContain(dividedStep);
  });

  it("puts every package of the root module in exactly one part, the engine in two", () => {
    expect(packages).toContain(`${root}/apps/engine/boot`);
    const divided = divideCorePackages(packages);
    expect(Object.keys(divided)).toEqual(parts);
    expect(Object.values(divided).flat().sort()).toEqual(
      [...packages, engine].sort(),
    );
    // Every prefix of a part still names something, so none is left stale.
    for (const part of parts)
      for (const prefix of coreParts[part].packages ?? [])
        expect(
          divided[part].some((name) =>
            `${name}/`.startsWith(`${root}/${prefix}/`),
          ),
          prefix,
        ).toBe(true);
    const added = `${root}/apps/engine/modules/new/domain/thing`;
    expect(divideCorePackages([...packages, added]).rest).toContain(added);
  });

  it("runs each test of the engine in exactly one of its two parts", () => {
    expect(divideCorePackages(packages).engine).toEqual([engine]);
    expect(divideCorePackages(packages).lasting).toEqual([engine]);
    // One pattern is what the one part runs and the other skips.
    const { skip } = coreParts.engine.tests;
    expect(coreParts.engine.tests).toEqual({ skip });
    expect(coreParts.lasting.tests).toEqual({ run: skip });
    const directory = "tests/engine";
    const tests = fs
      .readdirSync(directory)
      .filter((file) => file.endsWith("_test.go"))
      .flatMap((file) => [
        ...fs
          .readFileSync(path.join(directory, file), "utf8")
          .matchAll(/^func (Test\w+)\(t \*testing\.T\)/gmu),
      ])
      .map(([, name]) => name);
    expect(tests.filter((name) => new RegExp(skip, "u").test(name))).toEqual(
      tests.filter((name) => lastingEngineTests.includes(name)),
    );
    // None is left stale: each name is a test of the package.
    expect(lastingEngineTests.filter((name) => !tests.includes(name))).toEqual(
      [],
    );
  });

  it("refuses two parts of one package that do not divide its tests", () => {
    const shared = (one, two) => ({
      a: { packages: ["tests/engine"], tests: one },
      b: { packages: ["tests/engine"], tests: two },
      c: { packages: null },
    });
    for (const [one, two] of [
      [undefined, undefined],
      [{ run: "^A$" }, undefined],
      [{ run: "^A$" }, { skip: "^B$" }],
      [{ run: "^A$" }, { run: "^A$" }],
      [{ skip: "^A$" }, { skip: "^A$" }],
    ])
      expect(() => divideCorePackages(packages, shared(one, two))).toThrow(
        "CORE_PACKAGE_IN_TWO_PARTS",
      );
    // A part that narrows a package which no other part completes.
    for (const tests of [{ run: "^A$" }, { skip: "^A$" }])
      expect(() =>
        divideCorePackages(packages, {
          a: { packages: ["tests/engine"], tests },
          c: { packages: null },
        }),
      ).toThrow("CORE_TESTS_NOT_DIVIDED");
  });

  it("refuses a step or a package of no part or of two", () => {
    expect(() => assignCoreSteps([...stepIds, "new-check"])).toThrow(
      "CORE_STEP_NOT_IN_ONE_PART:new-check",
    );
    expect(() =>
      assignCoreSteps(["protocol"], {
        a: { steps: ["protocol"] },
        b: { steps: ["protocol"] },
      }),
    ).toThrow("CORE_STEP_NOT_IN_ONE_PART:protocol:a,b");
    const two = {
      a: { packages: ["apps/engine/modules/chat"] },
      b: { packages: ["apps/engine/modules/chat/app"] },
      c: { packages: null },
    };
    expect(() =>
      divideCorePackages([`${root}/apps/engine/modules/chat/app/x`], two),
    ).toThrow("CORE_PACKAGE_IN_TWO_PARTS");
    for (const rest of [
      { a: { packages: ["apps/engine/boot"] } },
      { a: { packages: null }, b: { packages: null } },
    ])
      expect(() => divideCorePackages(packages, rest)).toThrow(
        "CORE_REST_PART_NOT_ONE",
      );
    expect(() => divideCorePackages(["example.invalid/x"])).toThrow(
      "CORE_PACKAGE_FOREIGN",
    );
    // `go test` without a package would test one directory and pass.
    expect(() => divideCorePackages([`${root}/apps/engine/boot`])).toThrow(
      "CORE_PART_WITHOUT_PACKAGES",
    );
    expect(() => corePartSteps(whole(true), "other", () => packages)).toThrow(
      "CORE_PART_UNKNOWN",
    );
  });
});

describe("the entry point of the core gate", () => {
  let directory;
  let nestedModule;
  const write = (file, text, mode) => {
    const target = path.join(directory, file);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, text, { mode });
  };
  beforeAll(() => {
    directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-core-parts-"));
    directory = fs.realpathSync(directory);
    for (const file of ["check-core.mjs", "core-test-plan.mjs"])
      write(
        `tooling/${file}`,
        fs.readFileSync(path.join("tooling", file), "utf8"),
      );
    nestedModule = "resources/native/go/go.mod";
    write(nestedModule, "module farol.local/native\n");
    // Every Node tool of the gate records its own command line.
    for (const step of whole(true)) {
      const [file] = step.args ?? [];
      if (step.executable !== "node") continue;
      const fsModule = file.endsWith(".mjs")
        ? 'import fs from "node:fs";\n'
        : 'const fs = require("node:fs");\n';
      write(
        file,
        fsModule +
          'fs.appendFileSync(process.env.LOG, JSON.stringify(["node", ...process.argv.slice(1)]) + "\\n");\n' +
          "if (process.env.RED && process.argv.join(' ').includes(process.env.RED)) process.exit(1);\n",
      );
    }
  }, TIMEOUT);
  afterAll(() => fs.rmSync(directory, { recursive: true, force: true }));

  // What one run of the entry point executed, `go list` aside. `red` is a
  // pattern: every tool whose command line holds it fails.
  const run = (args, red = "") => {
    const log = path.join(directory, "log");
    fs.rmSync(log, { force: true });
    write("packages", packages.join("\n") + "\n");
    write(
      "bin/go",
      `#!/bin/sh
if [ "$1" = list ]; then cat "${directory}/packages"; exit; fi
printf '["go","%s"' "$PWD" >> "$LOG"
for arg in "$@"; do printf ',"%s"' "$arg" >> "$LOG"; done
printf ']\\n' >> "$LOG"
case "go $*" in *"$RED"*) [ -z "$RED" ] || exit 1;; esac
`,
      0o755,
    );
    const child = spawnSync(
      process.execPath,
      ["tooling/check-core.mjs", ...args],
      {
        cwd: directory,
        encoding: "utf8",
        env: { PATH: `${directory}/bin:/usr/bin:/bin`, LOG: log, RED: red },
      },
    );
    return {
      status: child.status,
      output: child.stdout + child.stderr,
      commands: fs.existsSync(log)
        ? fs
            .readFileSync(log, "utf8")
            .split("\n")
            .filter(Boolean)
            .map((line) => JSON.parse(line))
        : [],
    };
  };
  const isRootRace = ([tool, cwd, command]) =>
    tool === "go" && cwd === directory && command === "test";

  it(
    "without an argument runs everything, and its parts add up to that",
    () => {
      const all = run([]);
      expect(all.status, all.output).toBe(0);
      expect(all.commands).toHaveLength(
        whole(true).filter((step) => step.executable).length,
      );
      expect(all.commands.filter(isRootRace)).toEqual([
        ["go", directory, "test", "-p=2", "-race", "-timeout=20m", "./..."],
      ]);
      // The whole gate prints its receipt and nothing of its own besides.
      expect(all.output.replace(/^Nested release.*\n/mu, "")).toBe(
        JSON.stringify({
          schema: "farol-core-test-completion/1",
          completedSteps: whole(true).map((step) => step.id),
          nested: true,
          protocolFiles: coreProtocolFiles,
        }) + "\n",
      );

      const raced = [];
      const others = [];
      for (const part of parts) {
        const one = run([`--part=${part}`]);
        expect(one.status, one.output).toBe(0);
        // A part is never taken for the whole gate.
        expect(one.output).toContain(
          `{"schema":"farol-core-part-completion/1","part":"${part}"`,
        );
        expect(one.output).not.toContain("farol-core-test-completion");
        const receipt = JSON.parse(one.output.trim().split("\n").at(-1));
        expect(receipt.protocolFiles).toEqual(
          receipt.completedSteps.includes("protocol")
            ? coreProtocolFiles
            : undefined,
        );
        const race = one.commands.filter(isRootRace);
        expect(race).toHaveLength(1);
        const narrowed = Object.entries(coreParts[part].tests ?? {}).map(
          ([flag, pattern]) => `-${flag}=${pattern}`,
        );
        const flags = ["-p=2", "-race", "-timeout=20m", ...narrowed];
        const head = ["go", directory, "test", ...flags];
        expect(race[0].slice(0, head.length)).toEqual(head);
        raced.push(...race[0].slice(head.length));
        others.push(...one.commands.filter((command) => !isRootRace(command)));
      }
      expect(raced.sort()).toEqual([...packages, engine].sort());
      const sorted = (commands) => commands.map((c) => c.join(" ")).sort();
      expect(sorted(others)).toEqual(
        sorted(all.commands.filter((command) => !isRootRace(command))),
      );
    },
    TIMEOUT,
  );

  it(
    "runs every step of a part after a red one, and then fails",
    () => {
      const green = run(["--part=rest"]);
      expect(green.status, green.output).toBe(0);
      // The first step and the root race run are red.
      for (const [red, id] of [
        ["generate-desktop-wire", "generated-wire"],
        ["go test -p=2 -race", "root-go-race"],
      ]) {
        const one = run(["--part=rest"], red);
        expect(one.status, one.output).not.toBe(0);
        expect(one.commands).toHaveLength(green.commands.length);
        expect(one.output).toContain(`core-step ${id} FAIL `);
        expect(one.output).toMatch(
          new RegExp(`^core-steps failed: .*${id}`, "mu"),
        );
        expect(one.output).not.toContain("completion");
      }
      // The whole gate still stops at its first red step.
      const all = run([], "generate-desktop-wire");
      expect(all.status, all.output).not.toBe(0);
      expect(all.commands).toHaveLength(1);
    },
    TIMEOUT,
  );

  it.each([
    ["an unknown part", ["--part=other"]],
    ["two parts", ["--part=computer", "--part=rest"]],
    ["a bare name", ["computer"]],
    ["an empty name", ["--part="]],
  ])("runs nothing for %s", (_name, args) => {
    const one = run(args);
    expect(one.status).not.toBe(0);
    expect(one.commands).toEqual([]);
  });
});
