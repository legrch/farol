// Which Go packages the Mac tests. The fixture trees are real modules listed by
// the real `go list`, which only reads files: no dependency and no network.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { discoverNativeCore } from "../../tooling/check-core-native.mjs";
import {
  nativeCoreSteps,
  planNativeCore,
} from "../../tooling/core-native-plan.mjs";

const TIMEOUT = 120_000;
const owned = [];
afterEach(() => {
  for (const root of owned.splice(0)) fs.rmSync(root, { recursive: true });
});

function tree(files) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-native-plan-"));
  owned.push(root);
  for (const [file, text] of Object.entries(files)) {
    fs.mkdirSync(path.join(root, path.dirname(file)), { recursive: true });
    fs.writeFileSync(path.join(root, file), text);
  }
  return root;
}

const source = (name, ...lines) => [`package ${name}`, ...lines, ""].join("\n");
const tagged = (tag, name, ...lines) =>
  `//go:build ${tag}\n\n` + source(name, ...lines);
const importing = (name, target) => source(name, `import _ "${target}"`);
const platformPackage = (directory, name) => ({
  [`${directory}/${name}.go`]: source(name),
  [`${directory}/${name}_darwin.go`]: source(name, "const Host = 1"),
  [`${directory}/${name}_other.go`]: tagged("!darwin", name, "const Host = 2"),
});

const ROOT = "github.com/legrch/farol";
const base = {
  "go.mod": `module ${ROOT}\n\ngo 1.27.3\n`,
  "apps/engine/boot/container/container.go": source("container"),
  "plain/plain.go": source("plain"),
  "plain/plain_test.go": source("plain"),
};
const nested = {
  "resources/native/go/go.mod": "module farol.local/native\n\ngo 1.27.3\n",
  "resources/native/go/plain/plain.go": source("plain"),
};
const complete = {
  ...base,
  ...nested,
  ...platformPackage("platform", "platform"),
  "probe/probe.go": source("probe"),
  "probe/probe_darwin_test.go": source("probe"),
  "outer/outer.go": source("outer"),
  "outer/outer_test.go": tagged("darwin", "outer_test"),
  "importer/importer.go": importing("importer", ROOT + "/platform"),
  "indirect/indirect.go": importing("indirect", ROOT + "/importer"),
  "witness/witness.go": source("witness"),
  "witness/witness_test.go": importing("witness_test", ROOT + "/platform"),
  "host/host.go": source(
    "host",
    'import r "runtime"',
    "var Mac = r.GOOS == `darwin`",
  ),
  "dotted/dotted.go": source(
    "dotted",
    'import . "runtime"',
    "var Mac = GOOS == `darwin`",
  ),
  "spaced/spaced.go": source(
    "spaced",
    'import "runtime"',
    "var Mac = runtime. /* host */",
    "\tGOOS == `darwin`",
  ),
  "kernel/kernel.go": source(
    "kernel",
    'import "syscall"',
    "var _ = syscall.Getpid",
  ),
  // Installed and ignored trees are not repository source.
  "node_modules/vendored/vendored.go": source("vendored"),
  "_output/scratch.go": source("scratch"),
  ".claude/worktrees/other/other.go": source("other"),
  "plain/testdata/sample.go": source("sample"),
  ...platformPackage("resources/native/go/archive", "archive"),
};

const plan = (root) => planNativeCore(discoverNativeCore(root));
const summary = (result) =>
  result.modules.map(({ dir, selected, left }) => ({
    dir,
    selected: Object.fromEntries(
      selected.map(({ rel, reasons }) => [rel, reasons.join(",")]),
    ),
    left,
  }));

describe("Darwin Go package selection", () => {
  it(
    "selects what differs by platform in both modules and leaves the rest",
    () => {
      expect(summary(plan(tree(complete)))).toEqual([
        {
          dir: ".",
          selected: {
            "apps/engine/boot/container": "always",
            dotted: "goos",
            host: "goos",
            importer: "imports",
            kernel: "kernel",
            outer: "tests",
            platform: "files",
            probe: "tests",
            spaced: "goos",
            witness: "imports",
          },
          // indirect (imports are direct only) and plain
          left: 2,
        },
        {
          dir: "resources/native/go",
          selected: { archive: "files" },
          left: 1,
        },
      ]);
    },
    TIMEOUT,
  );

  it.each([
    [
      "a listing that go refuses",
      { "broken/a.go": source("a"), "broken/b.go": source("b") },
      /Command failed/u,
    ],
    [
      "a directory that neither platform builds",
      { "windows/only.go": tagged("windows", "only") },
      "CORE_NATIVE_PACKAGE_UNKNOWN:.:windows",
    ],
    [
      "a module that is not listed",
      { "other/go.mod": "module farol.local/other\n\ngo 1.27.3\n" },
      "CORE_NATIVE_MODULE_UNKNOWN:other",
    ],
  ])(
    "fails on %s",
    (_name, files, error) => {
      expect(() => plan(tree({ ...complete, ...files }))).toThrow(error);
    },
    TIMEOUT,
  );

  it.each([
    ["the root module", { ...base }, "CORE_NATIVE_SELECTION_EMPTY:."],
    [
      "the nested module",
      { ...base, ...nested, ...platformPackage("platform", "platform") },
      "CORE_NATIVE_SELECTION_EMPTY:resources/native/go",
    ],
  ])(
    "fails when no rule selects a package of %s",
    (_name, files, error) => {
      expect(() => plan(tree(files))).toThrow(error);
    },
    TIMEOUT,
  );

  it("fails when a listing is empty or a fixed package is gone", () => {
    const pkg = { ImportPath: "x", Rel: "x", GoFiles: [] };
    const module = { dir: ".", darwin: [pkg], linux: [pkg], sources: [] };
    for (const side of ["darwin", "linux"])
      expect(() =>
        planNativeCore({
          modules: [{ ...module, [side]: [] }],
          always: [],
          read: () => "",
        }),
      ).toThrow("CORE_NATIVE_LISTING_EMPTY:.");
    expect(() => planNativeCore({ modules: [module], read: () => "" })).toThrow(
      "CORE_NATIVE_REQUIRED_PACKAGE_MISSING",
    );
  });
});

describe("Go file lists", () => {
  const product = [
    "GoFiles",
    "CgoFiles",
    "CFiles",
    "CXXFiles",
    "MFiles",
    "HFiles",
    "FFiles",
    "SFiles",
    "SwigFiles",
    "SwigCXXFiles",
    "SysoFiles",
    "EmbedFiles",
  ];
  const tests = [
    "TestGoFiles",
    "XTestGoFiles",
    "TestEmbedFiles",
    "XTestEmbedFiles",
  ];
  // A package whose list differs, its importer and the importer's importer.
  const selection = (key) => {
    const listing = (files) =>
      [
        { ImportPath: "changed", [key]: files },
        { ImportPath: "importer", Imports: ["changed"] },
        { ImportPath: "indirect", Imports: ["importer"] },
      ].map((pkg) => ({ ...pkg, Rel: pkg.ImportPath }));
    const [root] = summary(
      planNativeCore({
        modules: [
          {
            dir: ".",
            darwin: listing(["host"]),
            linux: listing([]),
            sources: [],
          },
        ],
        always: [],
        read: () => "",
      }),
    );
    return root.selected;
  };

  it.each(product)("selects the package and its direct importer: %s", (key) => {
    expect(selection(key)).toEqual({ changed: "files", importer: "imports" });
  });

  it.each(tests)("selects the package alone: %s", (key) => {
    expect(selection(key)).toEqual({ changed: "tests" });
  });

  it(
    "leaves no list of the installed go unclassified",
    () => {
      const help = execFileSync("go", ["help", "list"], { encoding: "utf8" });
      const lists = [...help.matchAll(/^\s+(\w*Files)\s+\[\]string/gmu)].map(
        ([, name]) => name,
      );
      // Not sources of a platform: compiler output and excluded files.
      const other = ["CompiledGoFiles", "IgnoredGoFiles", "IgnoredOtherFiles"];
      expect(lists.filter((name) => !other.includes(name)).sort()).toEqual(
        [...product, ...tests].sort(),
      );
    },
    TIMEOUT,
  );
});

describe("Darwin core steps", () => {
  const selected = (...rels) => rels.map((rel) => ({ rel }));
  const both = {
    modules: [
      {
        dir: ".",
        selected: selected("apps/engine/boot/container", "pkg/profile"),
      },
      {
        dir: "resources/native/go",
        selected: selected("internal/releasearchive"),
      },
    ],
  };

  it("races the selection, vets everything and drives the built core", () => {
    expect(
      nativeCoreSteps(both, { node: "node", go: "go" }).map(
        ({ executable, args, cwd }) => [executable, args.join(" "), cwd ?? "."],
      ),
    ).toEqual([
      [
        "go",
        "test -p=2 -race -timeout=20m ./apps/engine/boot/container ./pkg/profile",
        ".",
      ],
      ["go", "vet ./...", "."],
      [
        "go",
        "test -p=2 -race ./internal/releasearchive",
        "resources/native/go",
      ],
      ["go", "vet ./...", "resources/native/go"],
      ["node", "tooling/check-ingress-native.mjs", "."],
      [
        "node",
        "node_modules/vitest/vitest.mjs run tests/contract/desktop-wire.test.ts",
        ".",
      ],
    ]);
  });

  it("never runs go test without a package", () => {
    expect(() =>
      nativeCoreSteps(
        { modules: [{ dir: ".", selected: [] }] },
        { node: "node", go: "go" },
      ),
    ).toThrow("CORE_NATIVE_SELECTION_EMPTY:.");
  });
});

describe("Darwin selection of this repository", () => {
  it(
    "keeps the known platform packages and leaves plain ones to Linux",
    () => {
      const [root, release] = plan(process.cwd()).modules;
      const names = root.selected.map(({ rel }) => rel);
      expect(names).toEqual(
        expect.arrayContaining([
          "apps/engine/boot/container",
          "apps/engine/modules/computer/infra/process",
          "apps/engine/modules/computer/infra/repos/mutation",
          "apps/engine/modules/release/infra/native/lock",
          "pkg/descriptor",
          "pkg/profile",
          "transport/desktop",
        ]),
      );
      expect(names).not.toContain("apps/engine/modules/chat/domain/turn");
      expect(names).not.toContain("apps/engine/kernel/domain/fence");
      expect(release.dir).toBe("resources/native/go");
      expect(release.selected.map(({ rel }) => rel)).toContain(
        "internal/releasearchive",
      );
      expect(root.left).toBeGreaterThan(root.selected.length);
    },
    TIMEOUT,
  );
});
