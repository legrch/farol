#!/usr/bin/env node
// What the files the product keeps may hold: codes, states, field names and file
// names, per store. An update can be rolled back, so the previous release reads
// what this build wrote. `record <tag>` writes the table of that release from
// its sources; `diff` prints what differs here and is not yet decided.
// tests/unit/release-vocabulary fails while anything is undecided.
//
//   node tooling/release-vocabulary.mjs record v0.5.34
//   node tooling/release-vocabulary.mjs diff
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
export const releaseTable = "tests/fixtures/release-vocabulary/release.json";
export const decisions = "tests/fixtures/release-vocabulary/decided.json";

// The modules' folders in the last release and here. A table recorded from a
// later release takes that release's folder in `was`.
const folders = (modules) => ({
  computer: `${modules}/computer`,
  chat: `${modules}/chat`,
  task: `${modules}/task`,
  release: `${modules}/release`,
});
const was = folders("modules");
const now = folders("apps/engine/modules");
const desktop = "apps/desktop";
const oldDesktop = "src/apps/desktop";
// A store is read from the sources that write and decode it. A path is a file or
// a directory; one that a side does not have contributes nothing to that side.
// `rewritten` marks a store whose release side was written in TypeScript: its
// sources spell words of their own, so only the words added here are compared.
// `apart` names the files beside a codec that write nothing to the store, among
// the listed files and among the declarations that they reach.
export const stores = {
  "computer-journal": {
    release: [`${was.computer}/infra/repos/mutation`],
    current: [`${now.computer}/infra/repos/mutation`],
  },
  "computer-access": {
    release: [`${was.computer}/infra/repos/access`],
    current: [`${now.computer}/infra/repos/access`],
    // The live root that shares the store: locks and functions, never a record.
    apart: [`${now.computer}/infra/repos/access/root.go`],
  },
  "computer-fence": {
    rewritten: true,
    release: ["src/modules/computer/infra/mcp/execution-fence.ts"],
    current: [`${now.computer}/infra/repos/fence/codec.go`],
  },
  config: {
    rewritten: true,
    release: [
      "src/pkg/product-settings",
      "src/apps/desktop/workspace-continuity-writer.ts",
    ],
    current: [
      "document",
      "validator",
      "json",
      "output",
      "parser",
      "workspace",
      "codex",
      "connector",
    ].map((name) => `${now.computer}/domain/document/${name}.go`),
  },
  "operations-log": {
    rewritten: true,
    release: ["done", "failed", "pending", "refused", "unknown"]
      .map((name) => `${desktop}/renderer/${name}codes.ts`)
      .concat(
        `${desktop}/renderer/operations-vocabulary.ts`,
        `${desktop}/renderer/operations-contract.ts`,
        `${desktop}/renderer/operation-outcomes.ts`,
      ),
    // The words of codes that are only read, never written.
    apart: [`${now.computer}/domain/verdict/retired.go`],
    current: [
      `${now.computer}/domain/verdict/inventory.go`,
      `${now.computer}/domain/fields/codec.go`,
      `${now.computer}/domain/audit/parse.go`,
      `${now.computer}/domain/audit/stored.go`,
    ],
  },
  "chat-conversation": {
    rewritten: true,
    release: [`${oldDesktop}/chatgpt-conversation-store.ts`],
    current: [
      `${now.chat}/infra/repos/conversation/codec.go`,
      `${now.chat}/domain/conversation/conversation.go`,
    ],
  },
  "chat-task-journal": {
    rewritten: true,
    release: [`${oldDesktop}/chatgpt-task-journal-record.ts`],
    current: [
      `${now.chat}/infra/repos/operation/codec.go`,
      `${now.chat}/domain/operation`,
    ],
  },
  "live-tasks": {
    rewritten: true,
    release: [
      `${oldDesktop}/live-task-record.ts`,
      "src/modules/chat/contract/product-task.ts",
    ],
    current: [
      `${now.chat}/infra/repos/registry/codec.go`,
      `${now.chat}/domain/conversation/lifecycle.go`,
      // The surviving page reports a cancellation to Restore. Read its
      // complete declaration here. Its Result field is distinct from the
      // separate model reply type turn.Result.
      `${now.chat}/domain/turn/cancel.go`,
    ],
  },
  "chat-lifecycle": {
    release: [`${was.chat}/infra/repos/lifecycle`],
    current: [`${now.chat}/infra/repos/lifecycle`],
    // Frames go to the caller, and of an intent the journal holds the digest.
    apart: ["frame", "intent"].map(
      (name) => `${now.chat}/infra/repos/lifecycle/${name}.go`,
    ),
  },
  "chat-handoff": {
    release: [`${was.chat}/infra/repos/handoff`],
    current: [`${now.chat}/infra/repos/handoff`],
  },
  "chat-sessions": {
    rewritten: true,
    release: [
      "src/modules/chat/infra/repo",
      `${oldDesktop}/summary-fence-recovery.ts`,
    ],
    current: [`${now.chat}/infra/repos/session`],
  },
  "task-journal": {
    release: [`${was.task}/infra/repos/task`],
    current: [`${now.task}/infra/repos/task`],
  },
  "quit-receipt": {
    rewritten: true,
    release: [`${oldDesktop}/quit-receipt.ts`],
    current: [
      `${desktop}/host/quit/record/receipt.ts`,
      `${desktop}/host/quit/record/store.ts`,
    ],
  },
  profile: {
    release: [`${desktop}/bridge/profile-storage.ts`],
    // The engine writes the profile; the desktop reads it.
    current: [
      `${desktop}/engine/bridge/release/storage.ts`,
      "pkg/profile/open.go",
      "pkg/profile/marker.go",
      "pkg/profile/prepare.go",
    ],
  },
  // Every name of a file the product creates or reads, wherever it is written.
  "file-names": {
    rewritten: true,
    release: ["apps", "boot", "modules", "pkg", "src"],
    current: ["apps/desktop", "apps/engine", "pkg", "src"],
    names: true,
  },
};

const source = /\.(go|ts|tsx)$/u;
const test = /(\.test\.|_test\.go$|\/testdata\/)/u;

// Comments that begin a line. A line that begins with a star is no comment by
// itself: Go embeds a pointer and stores through one that way.
const comments = /^[ \t]*(?:\/\/.*|\/\*[\s\S]*?\*\/)/gmu;

// The exported fields of every struct that no JSON tag names: encoding/json
// writes them under their Go names. The repositories of Computer map every
// domain struct to a row of their own. So a field of its domain is no new word,
// but still keeps a word of the release from being called gone: it ends in "?".
// A field of a function type is no word: encoding/json cannot write it.
const domain = /^apps\/engine\/modules\/computer\/domain\//u;
function goFields(code) {
  const names = [];
  for (const opening of code.matchAll(/\bstruct\s*\{/gu)) {
    let depth = 1;
    let body = "";
    for (
      let at = opening.index + opening[0].length;
      at < code.length && depth;
      at++
    ) {
      const byte = code[at];
      if (byte === "{") depth++;
      else if (byte === "}") depth--;
      else if (depth === 1) body += byte;
    }
    for (const line of body.split(/[\n;]/u)) {
      const field =
        /^\s*((?:[A-Z]\w*\s*,\s*)*[A-Z]\w*)[ \t]+(?!func\()[^\s=:(][^`]*?(`[^`]*`)?\s*(\/\/.*)?$/u.exec(
          line,
        );
      if (!field || /json:"([A-Za-z0-9_]+|-")/u.test(field[2] ?? "")) continue;
      names.push(...field[1].split(",").map((name) => name.trim()));
    }
  }
  return names;
}

/** The durable words of one source file. */
export function words(file, text) {
  const go = file.endsWith(".go");
  const code = (
    go
      ? text
          .replace(/^import \([\s\S]*?^\)/gmu, "")
          .replace(/^import .*$/gmu, "")
      : text.replace(/^(import|export)\b[^;]*?\bfrom\s+"[^"]+";/gmu, "")
  ).replace(comments, "");
  const patterns = [
    // A literal that reads as a name, a code or a state.
    /"([A-Za-z0-9_][A-Za-z0-9_.:/-]{0,80})"/gu,
    // A member of a JSON text written by hand.
    /\\"([A-Za-z0-9_]+)\\":/gu,
    ...(go
      ? [
          /json:"([A-Za-z0-9_]+)/gu,
          // A line of a raw list, as the log's vocabulary is kept.
          /^([A-Za-z0-9_][A-Za-z0-9_.:-]*)$/gmu,
        ]
      : [/^\s*([A-Za-z_][A-Za-z0-9_]*)\??:\s/gmu]),
  ];
  const named = patterns.flatMap((pattern) =>
    [...code.matchAll(pattern)].map((match) => match[1]),
  );
  if (!go) return named;
  const fields = goFields(code);
  return named.concat(
    domain.test(file) ? fields.map((name) => `${name}?`) : fields,
  );
}

/** The file names one source file spells: by their suffix, or one by one. */
export function fileNames(text) {
  return [
    ...text.matchAll(
      /["'`](\.?[A-Za-z0-9][A-Za-z0-9._%-]*\.(?:json|jsonl|lock|claim|attempt|commit|pending)|resume-held)["'`]/gu,
    ),
  ].map((match) => match[1]);
}

// The product's own name, alone or ending a bundle identifier, is pinned by the
// identity contract and is kept out of harness files.
const identity = /(^|\.)farol$/iu;

// The packages a Go source takes types from. A codec stores the types of the
// domain it imports and of what that domain imports, so a type is read because
// it is reached, not because the table above names it. The types of ports and
// services count too, since the last release declared some of its records there;
// their functions do not, for they judge a call and shape no stored value.
const imported =
  /^\s*(?:import\s+)?(?:(\w+)\s+)?"github\.com\/legrch\/farol\/((?:apps\/engine\/)?(?:modules\/\w+\/(?:domain|app)|(?:pkg\/)?kernel\/domain)[\w/]*)"/gmu;
// The settings document is its own store, read from the files that validate it.
const settings = [was, now].map(
  ({ computer }) => `${computer}/domain/document`,
);

// The top-level declarations of one file as gofmt lays them out: each begins at
// the first column and lasts until the next one. A group declares all its names.
function declarations(text) {
  const code = text.replace(comments, "");
  const starts = [...code.matchAll(/^(func|type|var|const)\b/gmu)];
  return starts.flatMap((start, at) => {
    const body = code.slice(start.index, starts[at + 1]?.index);
    // An interface holds no value, so what its methods name is not stored.
    if (/^type \w+(\[.*\])? interface\b/u.test(body)) return [];
    const receiver = /^func \((?:\w+ )?\*?(\w+)[^)]*\)/u.exec(body)?.[1];
    const names = /^\w+ \($/mu.test(body.split("\n", 1)[0])
      ? [...body.matchAll(/^\t(\w+(?:, \w+)*)/gmu)].flatMap((name) =>
          name[1].split(", "),
        )
      : [/^\w+ (\w+)/u.exec(body)?.[1]];
    return [{ kind: start[1], body, names: receiver ? [receiver] : names }];
  });
}

// What one text takes from those packages: a directory and a name in it.
function taken(imports, text) {
  const packages = new Map(
    [...imports.matchAll(imported)].map(([, alias, directory]) => [
      alias ?? path.posix.basename(directory),
      directory,
    ]),
  );
  return [...text.matchAll(/(?<![\w.])(\w+)\.([A-Z]\w*)/gu)].flatMap(
    ([, alias, name]) =>
      packages.has(alias) && !settings.includes(packages.get(alias))
        ? [[packages.get(alias), name]]
        : [],
  );
}

const loose = /\/app\/ports\/repo\/\w+\.go \w+(?:Params|Result)$/u;

// The texts one store is read from: the listed files whole, and of every other
// package the declarations they reach. A reached type brings its methods, the
// constants and variables that mention it and the functions that build it, since
// those say which values it can hold.
function sources(store, side, list, read) {
  const texts = [];
  const whole = new Set();
  const queue = [];
  for (const file of store[side].flatMap(list)) {
    if (whole.has(file) || !source.test(file) || test.test(file)) continue;
    if (store.apart?.includes(file)) continue;
    whole.add(file);
    const text = read(file);
    texts.push([file, text]);
    if (!store.names && file.endsWith(".go"))
      queue.push(...taken(text, text.replace(comments, "")));
  }
  const packages = new Map();
  const declared = (directory) => {
    if (!packages.has(directory))
      packages.set(
        directory,
        list(directory)
          .filter(
            (file) =>
              path.posix.dirname(file) === directory &&
              file.endsWith(".go") &&
              !test.test(file) &&
              !whole.has(file) &&
              !store.apart?.includes(file),
          )
          .flatMap((file) => {
            const text = read(file);
            return declarations(text)
              .filter((one) => one.kind !== "func" || /\/domain\b/u.test(file))
              .map((one) => ({ ...one, file, text }));
          }),
      );
    return packages.get(directory);
  };
  const reached = new Set();
  const used = new Set();
  while (queue.length) {
    const [directory, name] = queue.shift();
    if (reached.has(`${directory} ${name}`)) continue;
    reached.add(`${directory} ${name}`);
    const all = declared(directory);
    const isType = all.some(
      (one) => one.kind === "type" && one.names.includes(name),
    );
    const mention = new RegExp(`\\b${name}\\b`, "u");
    const built = new RegExp(`\\b${name}\\{`, "u");
    for (const one of all) {
      const takes =
        one.names.includes(name) ||
        (isType &&
          (one.kind === "func"
            ? built.test(one.body)
            : one.kind !== "type" && mention.test(one.body)));
      if (!takes || used.has(one)) continue;
      used.add(one);
      // The params and the result of a repository method are not stored: their
      // own field names say nothing, the types they carry still do.
      if (!(one.kind === "type" && loose.test(`${one.file} ${name}`)))
        texts.push([one.file, one.body]);
      queue.push(...taken(one.text, one.body));
      const own = new Set(all.flatMap((other) => other.names));
      for (const [word] of one.body.matchAll(/(?<![\w.])[A-Za-z_]\w*/gu))
        if (own.has(word)) queue.push([directory, word]);
    }
  }
  return texts;
}

/** Each store's words on one side, sorted, from a reader of that side. */
export function vocabulary(side, list, read) {
  const found = {};
  for (const [name, store] of Object.entries(stores)) {
    const all = new Set();
    for (const [file, text] of sources(store, side, list, read)) {
      for (const word of store.names ? fileNames(text) : words(file, text))
        all.add(word.replace(identity, "$1<product>"));
    }
    if (!all.size) throw Error(`no words of ${name} on the ${side} side`);
    found[name] = [...all].sort();
  }
  return found;
}

function working(entry) {
  const full = path.join(root, entry);
  if (!fs.existsSync(full)) return [];
  if (!fs.statSync(full).isDirectory()) return [entry];
  return fs
    .readdirSync(full, { withFileTypes: true })
    .filter(
      (child) => !["node_modules", "dist", "_output"].includes(child.name),
    )
    .flatMap((child) => working(`${entry}/${child.name}`));
}

/** The words of this tree, each source as `alter` would have it. */
export function currentVocabulary(alter = (file, text) => text) {
  return vocabulary("current", working, (file) =>
    alter(file, fs.readFileSync(path.join(root, file), "utf8")),
  );
}

function releaseVocabulary(tag) {
  const git = (...args) =>
    execFileSync("git", args, {
      cwd: root,
      encoding: "utf8",
      maxBuffer: 64 * 1024 * 1024,
    });
  const tracked = git("ls-tree", "-r", "--name-only", tag).split("\n");
  return vocabulary(
    "release",
    (entry) =>
      tracked.filter((file) => file === entry || file.startsWith(`${entry}/`)),
    (file) => git("show", `${tag}:${file}`),
  );
}

/** What differs between the release and here, and no decision names. */
export function undecided(release, current, decided) {
  const result = {};
  for (const name of Object.keys(stores)) {
    const before = new Set(release[name]);
    const now = new Set(current[name].filter((word) => !word.endsWith("?")));
    const kept = (word) => now.has(word) || current[name].includes(`${word}?`);
    const named = (side) =>
      new Set((decided[name] ?? []).flatMap((entry) => entry[side] ?? []));
    const added = named("added");
    const gone = named("gone");
    const difference = {
      added: [...now].filter((word) => !before.has(word) && !added.has(word)),
      gone: stores[name].rewritten
        ? []
        : [...before].filter((word) => !kept(word) && !gone.has(word)),
      // A decision about a word that no longer differs is removed.
      stale: [
        ...[...added].filter((word) => before.has(word) || !now.has(word)),
        ...[...gone].filter((word) => kept(word) || !before.has(word)),
      ],
    };
    if (Object.values(difference).some((words) => words.length))
      result[name] = difference;
  }
  return result;
}

const json = (file) =>
  JSON.parse(fs.readFileSync(path.join(root, file), "utf8"));

function main([command, tag]) {
  if (command === "record" && tag) {
    fs.writeFileSync(
      path.join(root, releaseTable),
      JSON.stringify(
        { release: tag, stores: releaseVocabulary(tag) },
        null,
        2,
      ) + "\n",
    );
  } else if (command === "diff") {
    const difference = undecided(
      json(releaseTable).stores,
      currentVocabulary(),
      fs.existsSync(path.join(root, decisions)) ? json(decisions) : {},
    );
    console.log(JSON.stringify(difference, null, 2));
  } else {
    throw Error("usage: release-vocabulary.mjs record <tag> | diff");
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href)
  main(process.argv.slice(2));
