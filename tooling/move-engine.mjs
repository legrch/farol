#!/usr/bin/env node
// Moves the engine to apps/engine in one step, on whatever tree is checked out:
//
//   cmd/farol   -> apps/engine/cmd/farol
//   boot        -> apps/engine/boot
//   modules     -> apps/engine/modules
//   pkg/kernel  -> apps/engine/kernel
//
// It moves the files, rewrites every place that names them and formats what it
// changed. It commits nothing. `node tooling/move-engine.mjs` refuses a dirty
// tree, and a tree that has nothing to move. When a branch is still to be merged,
// merge it first and run this again on the result.
//
// This file, tooling/move-engine.test.ts.txt and the `if (engineRoot)` guard they
// need in the architecture checker exist for the move alone. Delete the two files
// in the final candidate.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { compareFinding } from "./architecture-enforcement.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
process.chdir(root);

const engine = "apps/engine";
const moves = [
  ["cmd/farol", `${engine}/cmd/farol`],
  ["boot", `${engine}/boot`],
  ["modules", `${engine}/modules`],
  ["pkg/kernel", `${engine}/kernel`],
];
const repository = "github.com/legrch/farol";
const self = "tooling/move-engine.mjs";
const rootTest = "tooling/move-engine.test.ts.txt";
const copied = "tests/architecture/engine-root.test.ts";

// Records of what was: dated evidence, the last release, commits of history.
// Their paths name files as they stood.
const history = [
  ".gitleaksignore",
  "design-lab/",
  "docs/archive/",
  "docs/reconciliation/",
  "tests/fixtures/release-vocabulary/",
];
// Recorded data: a word about its owner in it is not worth a changed byte.
const recorded = /^tests\/fixtures\/[^/]+\.json$/u;
// Files that know both places, or that write the engine's paths from its own
// root. Only their entry in `edits` changes them.
const own = [
  self,
  rootTest,
  "tooling/check-go-architecture.mjs",
  "tooling/release-vocabulary.mjs",
  "tests/e2e/lib/owner-beta-update-pair.mjs",
  "tests/unit/owner-beta-update-pair.test.mjs",
];
// Decision records keep their text; their index says from where it reads. So do
// pages that tell of one past commit. Their links follow the files.
const linksOnly = [
  "docs/agent-workflows/verification.md",
  "docs/chat-context/",
  "docs/decisions/",
  "docs/identity-physical.md",
  "docs/inference/",
  "docs/model-capabilities/",
  "docs/reference/acceptance-history.md",
  "docs/reference/readme-history-2026-10-09.md",
];
// What was run for one platform record, in the words of that day.
const past = /^Platform record `.*$/gmu;
// TypeScript rules: every `modules` and `boot` here is the one under src/.
const typescript = [
  "tooling/check-architecture.mjs",
  "tooling/ts-architecture-enforcement.json",
  "tests/architecture/architecture.test.ts",
  "tests/architecture/ts-architecture.test.ts",
  "tests/architecture/fixtures/",
  "tests/fixtures/ts-architecture/",
];
// Trees invented by a test, and rules: a path that no file has is meant all the
// same.
const invented = [
  "docs/tools/test_check.py",
  "AGENTS.md",
  "docs/architecture.md",
  "tests/architecture/go-architecture.test.ts",
  "tests/fixtures/go-architecture/cases.json",
  "tests/tooling/cloud-shards.test.mjs",
  "tests/tooling/core-native-plan.test.mjs",
  "tests/tooling/core-parts.test.mjs",
  "tests/unit/go-backend-build.test.mjs",
  "tooling/go-architecture-enforcement.json",
  "tooling/testops/languagegraph.test.mjs",
];

// What no rule can read out of the text. Each `from` is there exactly once.
const edits = {
  "tooling/check-go-architecture.mjs": [
    ['const engineRoot = "";', `const engineRoot = "${engine}";`],
    [
      'const kernelRoot = "pkg/kernel";',
      `const kernelRoot = "${engine}/kernel";`,
    ],
    [
      "if (engineRoot && entry.isFile()) placeReport(name, add);",
      "if (entry.isFile()) placeReport(name, add);",
    ],
  ],
  "tooling/release-vocabulary.mjs": [
    [
      'const now = folders("modules");',
      `const now = folders("${engine}/modules");`,
    ],
    [
      'current: ["apps/desktop", "boot", "modules", "pkg", "src"],',
      `current: ["apps/desktop", "${engine}", "pkg", "src"],`,
    ],
  ],
  "tooling/runtime-launch-manifest.mjs": [
    [
      'roots: ["src", "apps/desktop", "modules", "boot", "cmd"],',
      `roots: ["src", "apps/desktop", "${engine}", "cmd"],`,
    ],
  ],
  "tooling/test-scopes.mjs": [
    ['  "modules",\n  "boot",\n', `  "${engine}",\n`],
  ],
  "tooling/test-scope-plan.mjs": [
    [
      "/^modules\\/[^/]+\\/(app|domain)(\\/|$)/u",
      "/^apps\\/engine\\/modules\\/[^/]+\\/(app|domain)(\\/|$)/u",
    ],
    [
      "/^(boot|gen|modules|pkg|tests\\/(native|fixtures|integration|engine)|transport)(\\/|$)/u",
      "/^(apps\\/engine|gen|pkg|tests\\/(native|fixtures|integration|engine)|transport)(\\/|$)/u",
    ],
  ],
  "tooling/check-source-slicing.mjs": [
    [
      "under src/, apps/, boot/, modules/,\n// pkg/, transport/,",
      "under src/, apps/,\n// pkg/, transport/,",
    ],
  ],
  "tests/tooling/core-parts.test.mjs": [
    [
      '{ a: { packages: ["boot"] } }',
      `{ a: { packages: ["${engine}/boot"] } }`,
    ],
  ],
  "AGENTS.md": [
    [
      "- The Go modules are `modules/{computer,task,chat,release}`.",
      "- The engine's Go code lives in `apps/engine`: `cmd`, `boot`, `modules` and\n" +
        "  `kernel`. The root holds one `go.mod`, `api`, `gen`, the kits in `pkg`, `transport`\n" +
        "  and `tests`; no second root of modules is admitted.\n" +
        "- The Go modules are `apps/engine/modules/{computer,task,chat,release}`.",
    ],
    ["Root\n  `boot/` composes Go;", "`apps/engine/boot/`\n  composes Go;"],
    [
      "- Shared Go code lives in `pkg/`: `pkg/kernel/domain`",
      "- Shared Go code lives in the root `pkg/` and in the engine's kernel:\n  `pkg/kernel/domain`",
    ],
    ["the `boot/` shape,", "the shape of `boot`,"],
  ],
  "docs/architecture.md": [
    [
      "under `src/`, `apps/`, `boot/`,\n`modules/`, `pkg/`, `transport/`, `cmd/` or `tooling/`.",
      "under `src/`, `apps/`,\n`pkg/`, `transport/`, `cmd/` or `tooling/`.",
    ],
    [
      "The accepted Go layout uses `modules/",
      "The engine's code lives in `apps/engine`: `cmd`, `boot`, `modules` and `kernel`.\n" +
        "The root keeps one `go.mod`, `api`, `gen`, the kits in `pkg`, `transport`, `tests` and\n" +
        "the development tool `cmd/dev`.\n\n" +
        "The accepted Go layout uses `modules/",
    ],
  ],
};
// The bare name of the package in the import pairs of the checker's own test,
// which also lists `"boot"` as a scope.
const pairs = "tests/architecture/go-architecture.test.ts";
const pair = /(?<=[[(]|[,+] |\n {6})"boot"/gu;
// The same for a text that may stand in any Go file, or in none: a test that
// walks the shared packages from the engine still reads the kernel.
const anywhere = [
  [
    '"../../../../cmd", "../../../../transport", "../../../../pkg"}',
    '"../../cmd", "../../kernel", "../../../../cmd", "../../../../transport", "../../../../pkg"}',
  ],
];

const fail = (code, detail = "") => {
  process.stderr.write(`${code}${detail && `: ${detail}`}\n`);
  process.exit(1);
};
const git = (...args) =>
  execFileSync("git", args, { encoding: "utf8", maxBuffer: 1 << 28 });
const names = () => git("ls-files", "-z").split("\0").filter(Boolean);
const within = (file, folder) =>
  file === folder ||
  file.startsWith(folder.endsWith("/") ? folder : `${folder}/`);
const among = (file, list) => list.some((entry) => within(file, entry));

const tracked = names();
const standing = moves.filter(([from]) =>
  tracked.some((file) => within(file, from)),
);
if (!standing.length)
  fail(
    "MOVE_ENGINE_NOTHING",
    `there is nothing to move, the engine is in ${engine}`,
  );
if (tracked.some((file) => within(file, engine)) || fs.existsSync(engine))
  fail("MOVE_ENGINE_TWO_ROOTS", `${engine} is there beside ${standing[0][0]}`);
if (standing.length !== moves.length) fail("MOVE_ENGINE_LAYOUT_UNKNOWN");
if (git("status", "--porcelain")) fail("MOVE_ENGINE_DIRTY", "commit first");

const files = new Set(tracked);
const folders = new Set(["."]);
for (const file of files)
  for (
    let at = path.posix.dirname(file);
    at !== ".";
    at = path.posix.dirname(at)
  )
    folders.add(at);
const exists = (name) => files.has(name) || folders.has(name);
const moved = (name) => {
  const entry = moves.find(([from]) => within(name, from));
  return entry ? entry[1] + name.slice(entry[0].length) : name;
};

// Does the path that starts at `from` in the old tree stand there? A pattern or
// a value ends what can be known, and a symbol after a package is no file.
function stands(from, rest) {
  const [, spelled, next = ""] = /^([\w./@-]*)([\s\S]?)/u.exec(rest);
  let name = (from + spelled).replace(/[./]+$/u, "");
  if (/[{<*$[(]/u.test(next) && spelled && !spelled.endsWith("/"))
    name = path.posix.dirname(name);
  if (exists(name)) return true;
  const symbol = /^(.*)\.([A-Z]\w*)$/u.exec(name);
  return Boolean(symbol && exists(symbol[1]));
}

// A mention written from the repository's root, or as an import.
const mention =
  /(^|[^\w./@%}:-]|\bfarol\/|\$\{(?:MODULE|ROOT|root)\}\/|\$\{prefix\}|(?<![\w./])\.\/)(cmd\/farol(?![\w-])|pkg\/kernel(?![\w-])|modules(?=\/[a-z{<*$`"')])|boot(?=\/(?:container\b|testdata\b|(?:[a-z]+\/)?[a-z0-9_]+\.go\b|[<{*`"'])))/gmu;
const boot = /(farol\/|\}\/|["'` ]\.\/)boot(?=["'`\s.])/gu;
function mentions(text, file) {
  const sure = among(file, invented);
  return text
    .replace(mention, (all, before, name, at) => {
      const rest = text.slice(at + all.length);
      return sure || stands(name, rest) ? before + moved(name) : all;
    })
    .replace(boot, `$1${engine}/boot`);
}

// A path written from the file's own folder, which may have moved, to something
// that may have moved. A path inside what moves together stays as it is.
const notes = [];
const relative = /(?<![\w./-])((?:\.\.\/)+)([\w.@/-]*)/gu;
const joined = /"\.\."(?:, "\.\.")*, "([\w.-]+)"(?:, "([\w.-]+)")?/gu;
function relatives(text, file) {
  const from = path.posix.dirname(file);
  const to = moved(from);
  const target = (name) => {
    const old = path.posix.join(from, name);
    const known = old.startsWith("_output") || exists(old.replace(/\/$/u, ""));
    return known || exists(path.posix.dirname(old)) ? old : null;
  };
  const changed = (old) =>
    old !== null &&
    !old.startsWith("..") &&
    old !== "." &&
    (exists(old.split("/")[0]) || old.startsWith("_output")) &&
    path.posix.relative(from, old) !== path.posix.relative(to, moved(old));
  return text
    .replace(relative, (all, up, rest) => {
      const old = target(up + rest);
      // Half of it moves and half stays, so a reader of the whole needs both.
      if (file.endsWith(".go") && /^(?:cmd|pkg)\/?$/u.test(old ?? ""))
        notes.push(`READS A DIVIDED FOLDER ${file}: ${all}`);
      if (!changed(old)) return all;
      const slash = all.endsWith("/") ? "/" : "";
      return path.posix.relative(to, moved(old.replace(/\/$/u, ""))) + slash;
    })
    .replace(joined, (all, first, second) => {
      const up = all.match(/"\.\."/gu).length;
      const old = path.posix.join(from, "../".repeat(up), first, second ?? "");
      if (!changed(old) || !(exists(old) || old.startsWith("_output")))
        return all;
      return path.posix
        .relative(to, moved(old))
        .split("/")
        .map((part) => `"${part}"`)
        .join(", ");
    });
}
// A path joined part by part from a root held in a value.
const parts =
  /(?<!"(?:\.\.|engine)", )"(modules)", (?="(?:chat|computer|release|task)")|(?<!"(?:\.\.|engine)", )"(cmd)", (?="farol")/gu;

function rewrite(file, text) {
  if (among(file, history) || among(file, typescript) || recorded.test(file))
    return text;
  if (!among(file, own)) {
    text = relatives(text, file);
    if (!among(file, linksOnly)) {
      const kept = text.match(past) ?? [];
      text = mentions(text, file)
        .replace(past, () => kept.shift())
        .replace(
          parts,
          (_, modules, cmd) => `"apps", "engine", "${modules ?? cmd}", `,
        );
      if (file === pairs) text = text.replace(pair, `"${engine}/boot"`);
      if (file.endsWith(".go"))
        for (const [from, to] of anywhere) text = text.replaceAll(from, to);
    }
  }
  return text;
}
function edited(file, text) {
  for (const [from, to] of edits[file] ?? []) {
    if (text.split(from).length !== 2)
      fail("MOVE_ENGINE_EDIT_LOST", `${file}: ${from}`);
    text = text.replace(from, () => to);
  }
  return text;
}
for (const file of Object.keys(edits))
  if (!files.has(file)) fail("MOVE_ENGINE_EDIT_LOST", file);

// Everything is worked out before the first file moves.
const results = new Map();
for (const file of tracked) {
  if (!fs.lstatSync(file).isFile()) continue;
  const bytes = fs.readFileSync(file);
  const text = bytes.toString("utf8");
  if (text.includes("\0") || !Buffer.from(text).equals(bytes)) continue;
  const next = rewrite(file, edited(file, text));
  if (next !== text) results.set(file, next);
}

fs.mkdirSync(`${engine}/cmd`, { recursive: true });
for (const [from, to] of moves) git("mv", from, to);
for (const [file, text] of results) fs.writeFileSync(moved(file), text);
// The negative cases of the new root cannot hold before it is there.
fs.copyFileSync(rootTest, copied);

const changed = [...results.keys()].map(moved);
const gofmt = (args, options) =>
  execFileSync("gofmt", args, { encoding: "utf8", ...options });
const sources = changed.filter((file) => file.endsWith(".go"));
for (let at = 0; at < sources.length; at += 500)
  gofmt(["-w", ...sources.slice(at, at + 500)]);
for (const file of changed.filter((name) =>
  /(?<!validator)\.go\.txt$/u.test(name),
))
  fs.writeFileSync(file, gofmt([], { input: fs.readFileSync(file, "utf8") }));

const rows = "tooling/go-architecture-enforcement.json";
const enforcement = JSON.parse(fs.readFileSync(rows, "utf8"));
enforcement.baseline.sort(compareFinding);
fs.writeFileSync(rows, JSON.stringify(enforcement));

// The Shell's compiler inputs are pinned by content, and their import lines
// changed. A new record says so: it holds no native qualification of its own.
const platformFile = "tooling/shell-platform.json";
const platform = JSON.parse(fs.readFileSync(platformFile, "utf8"));
const before = platform.id;
platform.id = before.replace(/\d+$/u, (number) => String(Number(number) + 1));
for (const input of platform.compilerInputs)
  input.sha256 = createHash("sha256")
    .update(fs.readFileSync(input.path))
    .digest("hex");
fs.writeFileSync(platformFile, JSON.stringify(platform));
const processPage = "docs/reference/modules/computer/infra/process.md";
fs.appendFileSync(
  processPage,
  `\nPlatform record \`${platform.id}\` pins the same sources under \`${engine}\`: only their import paths, and the order of those imports, differ from \`${before}\`. Its native qualification on macOS is NOT RUN and is owed before a release.\n`,
);
const index = "docs/decisions/README.md";
fs.appendFileSync(
  index,
  `\nThe records name the engine's files from the engine's root, \`${engine}\`:\n\`boot/\`, \`cmd/farol\` and \`modules/\` stand there, and \`pkg/kernel\` is\n\`${engine}/kernel\`.\n`,
);

const formatted = [
  ...new Set([...changed, rows, platformFile, processPage, index, copied]),
].filter((file) => /\.(?:[cm]?[jt]sx?|json|md|ya?ml)$/u.test(file));
execFileSync(
  "node_modules/.bin/prettier",
  ["--log-level=warn", "--write", ...formatted],
  { stdio: "inherit" },
);
git("add", "-A");

// An old path that stood in the old tree and was not rewritten: a rule is missing.
const left = /(?<![\w./@-])(?:boot|modules|pkg\/kernel|cmd\/farol)(?=\/)/gu;
for (const file of names()) {
  if (among(file, [...history, ...own, ...typescript, ...linksOnly])) continue;
  if (recorded.test(file) || file === copied) continue;
  const text = fs.readFileSync(file, "utf8").replace(past, "");
  for (const found of text.includes("\0") ? [] : text.matchAll(left))
    if (stands(found[0], text.slice(found.index + found[0].length)))
      notes.push(`LEFT ${file}: ${text.slice(found.index).split("\n")[0]}`);
}
for (const note of notes) process.stdout.write(`${note.slice(0, 200)}\n`);
process.stdout.write(`moved to ${engine}; ${changed.length} files rewritten\n`);
