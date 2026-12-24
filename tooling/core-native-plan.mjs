// Which Go packages the Mac must test. A package whose files, imports and
// platform checks are the same for Darwin and Linux is tested on Linux only, by
// `task test:core`. Pure: tooling/check-core-native.mjs reads the source tree.
import { goRaceTimeout } from "./core-test-plan.mjs";

// The composition root wires the Darwin adapters, whatever its own files say.
export const alwaysNative = Object.freeze([
  "github.com/legrch/farol/apps/engine/boot/container",
]);
// It builds the core for the host and drives that process over inherited pipes,
// unlike the other protocol files, which read source only.
export const nativeProtocolFiles = Object.freeze([
  "tests/contract/desktop-wire.test.ts",
]);

// Every list `go list` compiles into a package, by name.
const PRODUCT = [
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
const TESTS = [
  "TestGoFiles",
  "TestEmbedFiles",
  "XTestGoFiles",
  "XTestEmbedFiles",
];
const COMPILED = ["GoFiles", "CgoFiles", "TestGoFiles", "XTestGoFiles"];
const IMPORTS = ["Imports", "TestImports", "XTestImports"];
// Direct kernel calls behave per kernel and filesystem even where both
// platforms compile the same file.
const KERNEL = ["syscall", "golang.org/x/sys/unix"];

const values = (pkg, keys) => keys.flatMap((key) => pkg?.[key] ?? []);
const differs = (darwin, linux, keys) =>
  keys.some(
    (key) =>
      JSON.stringify([...(darwin?.[key] ?? [])].sort()) !==
      JSON.stringify([...(linux?.[key] ?? [])].sort()),
  );
const byImportPath = (list) =>
  new Map(list.map((pkg) => [pkg.ImportPath, pkg]));

// modules: [{ dir, darwin, linux, sources }]. darwin and linux are the
// `go list` packages of each platform, each with `Rel`, its directory inside
// the module; sources are the directories that hold Go files. read(dir, rel,
// file) returns the text of one of those files.
export function planNativeCore({ modules, always = alwaysNative, read }) {
  const listed = modules.map((module) => {
    const darwin = byImportPath(module.darwin);
    const linux = byImportPath(module.linux);
    if (!darwin.size || !linux.size)
      throw Error("CORE_NATIVE_LISTING_EMPTY:" + module.dir);
    const all = new Set([...darwin.keys(), ...linux.keys()]);
    const known = new Set(
      [...module.darwin, ...module.linux].map((pkg) => pkg.Rel),
    );
    const unknown = module.sources.filter((rel) => !known.has(rel));
    if (unknown.length)
      throw Error(
        "CORE_NATIVE_PACKAGE_UNKNOWN:" + module.dir + ":" + unknown.join(","),
      );
    return { dir: module.dir, darwin, linux, all };
  });
  const platformProducts = new Set(
    listed.flatMap(({ darwin, linux, all }) =>
      [...all].filter((name) =>
        differs(darwin.get(name), linux.get(name), PRODUCT),
      ),
    ),
  );
  for (const name of always)
    if (!listed.some((module) => module.darwin.has(name)))
      throw Error("CORE_NATIVE_REQUIRED_PACKAGE_MISSING:" + name);

  return {
    modules: listed.map(({ dir, darwin, linux, all }) => {
      const selected = [];
      let detected = 0;
      for (const [importPath, pkg] of darwin) {
        const other = linux.get(importPath);
        const pair = [pkg, other];
        const imports = pair.flatMap((item) => values(item, IMPORTS));
        const reasons = [];
        if (differs(pkg, other, PRODUCT)) reasons.push("files");
        if (differs(pkg, other, TESTS)) reasons.push("tests");
        if (imports.some((name) => platformProducts.has(name)))
          reasons.push("imports");
        // The bare word, so that a dot import, or a space or comment beside
        // the dot, cannot hide a check. Over-selecting only costs Mac time.
        if (
          pair.some((item) =>
            values(item, COMPILED).some((file) =>
              /\bGOOS\b/u.test(read(dir, item.Rel, file)),
            ),
          )
        )
          reasons.push("goos");
        if (imports.some((name) => KERNEL.includes(name)))
          reasons.push("kernel");
        if (reasons.length) detected++;
        if (always.includes(importPath)) reasons.push("always");
        if (reasons.length)
          selected.push({ importPath, rel: pkg.Rel, reasons });
      }
      // A rule must match on its own: the fixed list would otherwise hide a
      // listing that no longer tells the platforms apart.
      if (!detected) throw Error("CORE_NATIVE_SELECTION_EMPTY:" + dir);
      selected.sort((a, b) => (a.rel < b.rel ? -1 : 1));
      return { dir, selected, left: all.size - selected.length };
    }),
  };
}

export function nativeCoreSteps(plan, { node, go }) {
  const steps = plan.modules.flatMap(({ dir, selected }) => {
    // `go test` without a package would test the current directory only.
    if (!selected.length) throw Error("CORE_NATIVE_SELECTION_EMPTY:" + dir);
    const id = dir === "." ? "root" : "nested";
    const cwd = dir === "." ? {} : { cwd: dir };
    return [
      {
        id: id + "-go-race",
        executable: go,
        args: [
          "test",
          "-p=2",
          "-race",
          ...(dir === "." ? [goRaceTimeout] : []),
          ...selected.map(({ rel }) => (rel === "." ? "." : "./" + rel)),
        ],
        ...cwd,
      },
      { id: id + "-go-vet", executable: go, args: ["vet", "./..."], ...cwd },
    ];
  });
  return [
    ...steps,
    // Not selected by platform: these tests are gated, not tagged.
    {
      id: "ingress-native",
      executable: node,
      args: ["tooling/check-ingress-native.mjs"],
    },
    {
      id: "protocol-core",
      executable: node,
      args: ["node_modules/vitest/vitest.mjs", "run", ...nativeProtocolFiles],
    },
  ];
}

export function renderNativePlan(plan) {
  return plan.modules
    .flatMap(({ dir, selected, left }) => [
      `Module ${dir}: ${selected.length} packages for Darwin, ${left} left to Linux`,
      ...selected.map(({ rel, reasons }) => `  ${rel} (${reasons.join(", ")})`),
    ])
    .join("\n");
}
