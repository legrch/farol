#!/usr/bin/env node
// Moves what is left of transport/desktop into kits, on whatever tree is checked
// out, so that no `transport` folder remains:
//
//   the envelope of a call, its decoding and its answers -> pkg/envelope
//   the framed request server                            -> pkg/server
//   the private socket and its peer check                -> pkg/socket
//   the ordered close of one served application          -> pkg/lifetime
//
// It moves the files, rewrites every import and every place that names the
// folder, and formats what it changed. It commits nothing.
// `node tooling/move-transport.mjs` refuses a dirty tree, a tree that has nothing
// to move, and a folder in which a file still names a module: what an application
// decides leaves first. When a branch is still to be merged, merge it first and
// run this again on the result. Move the engine to apps/engine first when both moves
// are due: that script looks for texts that this one changes.
//
// This file exists for the move alone. Delete it in the final candidate.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
process.chdir(root);

const folder = "transport/desktop";
const repository = "github.com/legrch/farol";
const generated = `${repository}/gen/desktop/v1`;
// The files of each kit by their stem. A platform and a test follow their file.
const kits = {
  envelope: ["envelope", "request", "result", "id", "decimal", "wire", "merge"],
  server: ["server", "serve"],
  socket: ["socket", "system", "unsupported"],
  lifetime: ["lifetime"],
};
const about = {
  envelope: `// Package envelope is one desktop call and its answer: the request a method
// receives, the outcome it gives, how both are decoded and checked against the
// closed wire, and the sets of methods a composition joins.
`,
  server: `// Package server serves the methods of one connection over framed streams: it
// admits each request in its order, bounds what runs beside it and answers once.
`,
  socket: `// Package socket serves published methods on a private Unix socket to processes of
// the same user.
`,
  lifetime: `// Package lifetime is the context of one served application and its one ordered
// close.
`,
};
// All that a moved file may name of the generated wire (the same list as the
// architecture checker's).
const wire = new Set(
  `Request Response Outcome Fault Identity Context Handshake Status Call
  ProtocolMajor ProtocolMinor MaxConsecutiveInvalidRequests MethodNames
  KnownMethod RequiresOperationID AnsweredInOrder Validate`.split(/\s+/u),
);

// Records of what was: their paths name files as they stood.
const history = ["docs/archive/", "docs/reconciliation/"];

// What no rule can read out of the text. Each `from` is there exactly once.
const edits = {
  "tooling/cloud-shards.mjs": [
    [
      '  "transport/desktop": 26,\n',
      '  "pkg/server": 12,\n  "pkg/socket": 14,\n',
    ],
  ],
  "tooling/test-scopes.mjs": [['  "transport",\n', ""]],
  "tooling/test-scope-plan.mjs": [["|transport)(\\/|$)", ")(\\/|$)"]],
  "tooling/check-source-slicing.mjs": [
    ["pkg/, transport/, cmd/", "pkg/, cmd/"],
    ["pkg|transport|cmd", "pkg|cmd"],
  ],
  "tests/tooling/core-native-plan.test.mjs": [
    ['"transport/desktop"', '"pkg/socket"'],
  ],
  "tests/unit/operations-outcome-inventory.ts": [
    [
      '  "transport/desktop",\n',
      '  "pkg/envelope",\n  "pkg/server",\n  "pkg/socket",\n',
    ],
  ],
  "apps/desktop/bridge/answers.test.ts": [
    [
      '  "transport/desktop",\n',
      '  "pkg/envelope",\n  "pkg/server",\n  "pkg/socket",\n',
    ],
  ],
  "tests/e2e/go-core-startup.e2e.mjs": [
    ["transport/desktop/lifetime.go", "pkg/lifetime/lifetime.go"],
  ],
  "tests/contract/route-turn.test.ts": [
    ["(transport/desktop)", "(pkg/server)"],
  ],
  // Once the folder is empty the rule blocks, and the floor keeps it so.
  "tests/architecture/go-architecture.test.ts": [
    [
      "const migratedFloor: Record<string, string[]> = {\n",
      'const migratedFloor: Record<string, string[]> = {\n  GO_TRANSPORT_ROOT: ["transport"],\n',
    ],
  ],
  "tests/integration/computerroot/connectorprocesswire_test.go": [
    ["(transport/desktop server.go)", "(pkg/server/server.go)"],
  ],
  "docs/architecture.md": [["`pkg/`, `transport/`, ", "`pkg/`, "]],
  "docs/desktop-core.md": [
    ["`transport/desktop.New`", "`server.New`"],
    ["maps `desktop.Request`", "maps `envelope.Request`"],
    ["`transport/desktop.Result`", "`envelope.Result`"],
  ],
  "docs/development/ci.md": [["`transport/desktop`", "`pkg/socket`"]],
  "docs/testing-standalone.md": [["./transport/desktop", "./pkg/socket"]],
  "docs/reference/readme-history-2026-10-09.md": [
    ["](../../transport/desktop/)", "](../../pkg/server/)"],
  ],
  "docs/reference/modules/computer/connector.md": [
    [
      "`Method.Ahead` in `transport/desktop/envelope.go`",
      "`Method.Ahead` in `pkg/envelope/envelope.go`",
    ],
  ],
  "docs/decisions/0002-uniform-names-tests-composition.md": [
    [
      "the shared `transport/desktop` server. It never",
      "the framed kits `pkg/envelope`, `pkg/server` and `pkg/socket`. It never",
    ],
    ["`transport/desktop` or a\nkit.", "a kit."],
    [
      "`transport/desktop` remains the shared server and\nimports no module adapter.",
      "the framed kits import no module\nadapter.",
    ],
    [
      "desktop adapters, `transport/desktop`, other kits",
      "desktop adapters, other kits",
    ],
    [
      "the desktop one in `transport/desktop`.",
      "the desktop one in `pkg/envelope`.",
    ],
    [
      "The code they are for still stands\nin `transport/desktop`. That folder only gets smaller: `GO_TRANSPORT_ROOT` holds\none row for each file of it, and refuses a `transport` under `apps/engine`.",
      "`GO_TRANSPORT_ROOT`\nrefuses a `transport` at the root and under `apps/engine`.",
    ],
  ],
  "docs/decisions/0003-command-adapters.md": [
    [
      "(a subpackage of its own feature included), `transport/desktop`,",
      "(a subpackage of its own feature included), a framed kit,",
    ],
  ],
};
// Decision records keep what they say of the day they were made.
const kept = ["docs/decisions/"];

// These stand only once another branch is merged: the engine's move, or the one
// that takes the workspace handlers out of the folder.
const later = {
  "apps/engine/modules/computer/rpc/workspace/refusal.go": [
    [
      "shared mapping of transport/desktop reads",
      "shared mapping of pkg/envelope reads",
    ],
  ],
  "AGENTS.md": [
    ["the kits in `pkg`, `transport`\n  and", "the kits in `pkg`\n  and"],
  ],
  "docs/architecture.md": [
    ["the kits in `pkg`, `transport`, `tests`", "the kits in `pkg`, `tests`"],
  ],
};
// A test that walks the source roots names each of them.
const walked = /"(?:\.\.\/)+transport", /u;

const fail = (code, detail = "") => {
  process.stderr.write(`${code}${detail && `: ${detail}`}\n`);
  process.exit(1);
};
const git = (...args) =>
  execFileSync("git", args, { encoding: "utf8", maxBuffer: 1 << 28 });
const within = (file, place) => file === place || file.startsWith(`${place}/`);

const tracked = git("ls-files", "-z").split("\0").filter(Boolean);
const moving = tracked.filter((file) => within(file, "transport"));
if (!moving.length)
  fail(
    "MOVE_TRANSPORT_NOTHING",
    "there is nothing to move, no transport is left",
  );
if (git("status", "--porcelain")) fail("MOVE_TRANSPORT_DIRTY", "commit first");

// The text in runs of code, comments and literals.
function runs(text) {
  const out = [];
  let code = 0;
  let i = 0;
  const push = (kind, from, to) => {
    if (to > from) out.push({ kind, text: text.slice(from, to) });
  };
  while (i < text.length) {
    const char = text[i];
    let end = 0;
    let kind = "literal";
    if (text.startsWith("//", i)) {
      const at = text.indexOf("\n", i);
      end = at < 0 ? text.length : at;
      kind = "comment";
    } else if (text.startsWith("/*", i)) {
      end = text.indexOf("*/", i) + 2;
      kind = "comment";
    } else if (char === "`") end = text.indexOf("`", i + 1) + 1;
    else if (char === '"' || char === "'") {
      end = i + 1;
      while (text[end] !== char) end += text[end] === "\\" ? 2 : 1;
      end++;
    }
    if (!end) {
      i++;
      continue;
    }
    push("code", code, i);
    push(kind, i, end);
    code = i = end;
  }
  push("code", code, text.length);
  return out;
}
const codeOf = (text) =>
  runs(text)
    .map((run) => (run.kind === "code" ? run.text : '""'))
    .join("");
const rewriteCode = (text, change) =>
  runs(text)
    .map((run) => (run.kind === "code" ? change(run.text) : run.text))
    .join("");

// Every import of a file, and the text without its import declarations.
function imports(text) {
  const found = [];
  for (const [, block, single] of text.matchAll(
    /^import (?:\(\n([\s\S]*?)^\)|(.+))$/gmu,
  ))
    for (const line of (block ?? single).split("\n")) {
      const spec = /^\s*(?:([\w.]+)\s+)?"([^"]+)"/u.exec(line);
      if (spec) found.push({ alias: spec[1], path: spec[2] });
    }
  return found;
}
// The names a file declares at the top.
function declared(text) {
  const code = codeOf(text);
  const names = new Set();
  for (const [, name] of code.matchAll(
    /^(?:func|type|var|const) ([A-Za-z_]\w*)/gmu,
  ))
    names.add(name);
  for (const [, group] of code.matchAll(
    /^(?:var|const|type) \(\n([\s\S]*?)^\)/gmu,
  ))
    for (const [, name] of group.matchAll(/^\t([A-Za-z_]\w*)/gmu))
      names.add(name);
  return names;
}

const read = (file) => fs.readFileSync(file, "utf8");
const kitOf = (file) => {
  const stem = path.posix.basename(file).replace(/\.go$/u, "").split("_")[0];
  return Object.keys(kits).find((kit) => kits[kit].includes(stem));
};

// What an application decides leaves these files first.
const naming = [];
for (const file of moving) {
  if (
    path.posix.dirname(file) !== folder ||
    !file.endsWith(".go") ||
    !kitOf(file)
  )
    naming.push(`${file} has no place in a kit`);
  if (!file.endsWith(".go")) continue;
  const text = read(file);
  const test = file.endsWith("_test.go");
  for (const entry of imports(text)) {
    if (
      /\/farol\/(?:apps\/engine\/)?(?:modules|boot)(?:\/|$)/u.test(entry.path)
    )
      naming.push(`${file} imports ${entry.path}`);
    if (entry.path !== generated) continue;
    const alias = entry.alias ?? "desktop";
    for (const [, name] of codeOf(text).matchAll(
      new RegExp(`(?<![\\w.])${alias}\\.(\\w+)`, "gu"),
    ))
      if (!wire.has(name)) naming.push(`${file} uses ${alias}.${name}`);
  }
  // A test may play an owner with the names of the generated vocabulary, because
  // the server admits no other.
  if (test) continue;
  for (const run of runs(text)) {
    const word =
      run.kind === "literal"
        ? /\b(?:chat|computer|task|release)\b/u
        : /\b(?:Chat|Computer|Task|Release)[A-Z]\w*|\bmodules\/\w+|\b(?:[Cc]hat|[Cc]omputer)\b/u;
    const name = word.exec(run.text);
    if (name) naming.push(`${file} names ${name[0]}`);
  }
}
if (naming.length)
  fail("MOVE_TRANSPORT_NAMES_MODULE", [...new Set(naming)].join("\n  "));
for (const kit of Object.keys(kits))
  if (
    tracked.some((file) => within(file, `pkg/${kit}`)) ||
    fs.existsSync(`pkg/${kit}`)
  )
    fail("MOVE_TRANSPORT_TWO_PLACES", `pkg/${kit} is there already`);

// Who owns each name of the old package.
const owner = new Map();
const hidden = new Map();
for (const file of moving)
  for (const name of declared(read(file))) {
    if (/^[A-Z]/u.test(name)) {
      if (!/^(?:Test|Benchmark|Fuzz|Example)/u.test(name))
        owner.set(name, kitOf(file));
    } else if (!file.endsWith("_test.go")) hidden.set(name, kitOf(file));
  }

// The name under which a file reads a kit. A file or a package that uses the
// kit's word for something else gets a longer one.
function nameFor(kit, text, taken) {
  const others = imports(text)
    .filter((entry) => entry.path !== `${repository}/${folder}`)
    .map((entry) => entry.alias ?? entry.path.split("/").at(-1));
  const word = new RegExp(`(?<![\\w.])${kit}\\b(?!\\.[A-Z])`, "u");
  const code = codeOf(text.replace(/^package .*$/mu, "")).replace(
    /^import (?:\([\s\S]*?^\)|.*)$/gmu,
    "",
  );
  return others.includes(kit) || taken.has(kit) || word.test(code)
    ? `desktop${kit}`
    : kit;
}
const line = (kit, name) =>
  `${name === kit ? "" : `${name} `}"${repository}/pkg/${kit}"`;

// Everything is worked out before the first file moves.
const results = new Map();
const destination = (file) => `pkg/${kitOf(file)}/${path.posix.basename(file)}`;
for (const file of moving) {
  const own = kitOf(file);
  let text = read(file);
  const names = new Map();
  const taken = new Set();
  for (const other of moving)
    if (kitOf(other) === own)
      for (const name of declared(read(other))) taken.add(name);
  const strange = new Set();
  text = rewriteCode(text, (code) =>
    code.replace(
      /(?<![\w.])([A-Za-z_]\w*)(?!\w)(?!\s*:(?!=))/gu,
      (all, name) => {
        if (hidden.has(name) && hidden.get(name) !== own && !taken.has(name))
          strange.add(name);
        const kit = owner.get(name);
        if (!kit || kit === own) return all;
        if (!names.has(kit)) names.set(kit, nameFor(kit, read(file), taken));
        return `${names.get(kit)}.${name}`;
      },
    ),
  );
  // A short name may be a value of the file's own; only what it never declares
  // is another kit's.
  const code = codeOf(text);
  for (const name of strange)
    if (
      !new RegExp(
        `\\b${name}\\b[^\\n]*:=|[(,]\\s*${name}(?:, \\w+)* [\\w*.[\\]]+|\\b(?:var|range|const|type) ${name}\\b|^\\t${name} `,
        "mu",
      ).test(code)
    )
      naming.push(`${file} uses ${name} of pkg/${hidden.get(name)}`);
  text = text.replace(/^package desktop$/mu, `package ${own}`);
  const added = [...names].map(([kit, name]) => line(kit, name));
  if (added.length) {
    if (/^import \(\n/mu.test(text))
      text = text.replace(/^import \(\n([\s\S]*?)^\)/mu, (all, block) => {
        const at = block.indexOf(`"${repository}/`);
        if (at < 0) return `import (\n${block}\n\t${added.join("\n\t")}\n)`;
        const start = block.lastIndexOf("\n", at) + 1;
        return `import (\n${block.slice(0, start)}\t${added.join("\n\t")}\n${block.slice(start)})`;
      });
    else
      text = text.replace(
        /^import (.+)$/mu,
        (all, single) => `import (\n\t${single}\n\n\t${added.join("\n\t")}\n)`,
      );
  }
  if (path.posix.basename(file) === `${own}.go`)
    text = text.replace(/^package /mu, `${about[own]}package `);
  results.set(destination(file), text);
}
if (naming.length) fail("MOVE_TRANSPORT_HIDDEN", naming.join("\n  "));
// A kit reads only those before it; a test of it stands in the same package.
const order = ["envelope", "server", "socket"];
const cycles = [...results].flatMap(([file, text]) =>
  imports(text)
    .map((entry) => order.indexOf(entry.path.split("/pkg/")[1]))
    .filter((at) => at > order.indexOf(file.split("/")[1]))
    .map((at) => `${file} reads pkg/${order[at]}`),
);
if (cycles.length) fail("MOVE_TRANSPORT_CYCLE", cycles.join("\n  "));

const old = `${repository}/${folder}`;
const packages = new Map();
for (const file of tracked)
  if (file.endsWith(".go")) {
    const at = path.posix.dirname(file);
    if (!packages.has(at)) packages.set(at, []);
    packages.get(at).push(file);
  }
const unknown = [];
for (const file of tracked) {
  if (moving.includes(file) || !file.endsWith(".go")) continue;
  let text = read(file);
  if (walked.test(text)) {
    text = text.replace(walked, "");
    results.set(file, text);
  }
  const entry = imports(text).find((item) => item.path === old);
  if (!entry) continue;
  const alias = entry.alias ?? "desktop";
  if (alias === "." || alias === "_") {
    unknown.push(`${file} imports it as ${alias}`);
    continue;
  }
  const taken = new Set();
  for (const other of packages.get(path.posix.dirname(file)))
    for (const name of declared(read(other))) taken.add(name);
  const original = text;
  const names = new Map();
  const pattern = new RegExp(`(?<![\\w.])${alias}\\.([A-Za-z_]\\w*)`, "gu");
  const change = (sure) => (part) =>
    part.replace(pattern, (all, name) => {
      const kit = owner.get(name);
      if (!kit) {
        if (sure) unknown.push(`${file} reads ${alias}.${name}`);
        return all;
      }
      if (sure && !names.has(kit))
        names.set(kit, nameFor(kit, original, taken));
      return `${names.get(kit) ?? kit}.${name}`;
    });
  text = rewriteCode(text, change(true));
  text = runs(text)
    .map((run) => (run.kind === "comment" ? change(false)(run.text) : run.text))
    .join("");
  const lines = [...names].map(([kit, name]) => line(kit, name));
  text = text.replace(
    new RegExp(
      `^(\\t|import )(?:\\w+ )?"${old.replaceAll(".", "\\.")}"$`,
      "mu",
    ),
    (all, before) =>
      before === "\t"
        ? `\t${lines.join("\n\t")}`
        : lines.length === 1
          ? `import ${lines[0]}`
          : `import (\n\t${lines.join("\n\t")}\n)`,
  );
  results.set(file, text);
}
if (unknown.length)
  fail("MOVE_TRANSPORT_UNKNOWN_NAME", [...new Set(unknown)].join("\n  "));
// The engine's files stand under apps/engine after its move.
const standing = (name) =>
  [name, `apps/engine/${name}`].find((file) => tracked.includes(file));
for (const [name, changes] of Object.entries(edits)) {
  const file = standing(name);
  if (!file) fail("MOVE_TRANSPORT_EDIT_LOST", name);
  let text = results.get(file) ?? read(file);
  for (const [from, to] of changes) {
    if (text.split(from).length !== 2)
      fail("MOVE_TRANSPORT_EDIT_LOST", `${file}: ${from}`);
    text = text.replace(from, () => to);
  }
  results.set(file, text);
}
for (const [name, changes] of Object.entries(later))
  for (const [from, to] of changes) {
    const file = standing(name);
    if (!file) continue;
    const text = results.get(file) ?? read(file);
    if (text.includes(from))
      results.set(
        file,
        text.replace(from, () => to),
      );
  }
const rows = "tooling/go-architecture-enforcement.json";
const enforcement = JSON.parse(read(rows));
const rule = "GO_TRANSPORT_ROOT";
if (!enforcement.baseline.some((row) => row.code === rule))
  fail("MOVE_TRANSPORT_EDIT_LOST", `${rows}: ${rule}`);
enforcement.baseline = enforcement.baseline.filter((row) => row.code !== rule);
enforcement.migrated[rule] = ["transport"];
results.set(rows, JSON.stringify(enforcement));

for (const kit of Object.keys(kits)) fs.mkdirSync(`pkg/${kit}`);
for (const file of moving) git("mv", file, destination(file));
for (const [file, text] of results) fs.writeFileSync(file, text);

const changed = [...results.keys()];
const sources = changed.filter((file) => file.endsWith(".go"));
for (let at = 0; at < sources.length; at += 500)
  execFileSync("gofmt", ["-w", ...sources.slice(at, at + 500)]);
execFileSync(
  "node_modules/.bin/prettier",
  [
    "--log-level=warn",
    "--write",
    ...changed.filter((file) => /\.(?:[cm]?[jt]sx?|json|md)$/u.test(file)),
  ],
  { stdio: "inherit" },
);
git("add", "-A");

// A place that still names the folder: a rule is missing, or a person decides.
for (const file of git("ls-files", "-z").split("\0").filter(Boolean)) {
  if ([...history, ...kept].some((place) => file.startsWith(place))) continue;
  if (file === "tooling/move-transport.mjs" || !fs.lstatSync(file).isFile())
    continue;
  for (const text of read(file).split("\n"))
    if (/(?<![\w-])transport\/(?:desktop|cli)\b/u.test(text))
      process.stdout.write(`LEFT ${file}: ${text.trim()}\n`.slice(0, 200));
}
process.stdout.write(
  `moved ${moving.length} files to ${Object.keys(kits)
    .map((kit) => `pkg/${kit}`)
    .join(", ")}; ${changed.length - moving.length} files rewritten\n` +
    "The rule for transport/desktop in tooling/check-go-architecture.mjs and its cases admit nothing now: delete them.\n",
);
