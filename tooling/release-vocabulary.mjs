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
export const stores = {
  "computer-journal": {
    release: [
      `${was.computer}/infra/repos/mutation`,
      `${was.computer}/domain/mutation`,
      // The process records were declared by their service.
      `${was.computer}/app/services/process/port.go`,
    ],
    current: [
      `${now.computer}/infra/repos/mutation`,
      `${now.computer}/domain/mutation`,
    ],
  },
  "computer-access": {
    release: [
      `${was.computer}/infra/repos/access`,
      `${was.computer}/domain/authority`,
    ],
    current: [
      `${now.computer}/infra/repos/access`,
      `${now.computer}/domain/authority`,
    ],
  },
  "computer-fence": {
    rewritten: true,
    release: ["src/modules/computer/infra/mcp/execution-fence.ts"],
    current: [`${now.computer}/infra/repos/fence/codec.go`],
  },
  "connector-receipt": {
    rewritten: true,
    release: [
      "src/modules/computer/infra/mcp/connector-verification-receipt.ts",
    ],
    current: [`${now.computer}/domain/connector/receipt.go`],
  },
  config: {
    rewritten: true,
    release: [
      "src/pkg/product-settings",
      "src/apps/desktop/workspace-continuity-writer.ts",
    ],
    current: ["document", "validator", "json"].map(
      (name) => `${now.computer}/domain/document/${name}.go`,
    ),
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
    current: [
      `${now.computer}/domain/audit/inventory.go`,
      `${now.computer}/domain/audit/codec.go`,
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
      `${now.task}/infra/repos/registry/codec.go`,
      `${now.task}/domain/registry/task.go`,
    ],
  },
  "chat-lifecycle": {
    release: [
      `${was.chat}/infra/repos/lifecycle`,
      `${was.chat}/domain/recovery`,
      ...["lifecycle", "turn", "result", "handoff"].map(
        (name) => `${was.chat}/app/port/${name}.go`,
      ),
    ],
    current: [
      `${now.chat}/infra/repos/lifecycle`,
      `${now.chat}/domain/recovery`,
    ],
  },
  "chat-handoff": {
    release: [
      `${was.chat}/infra/repos/handoff`,
      `${was.chat}/domain/handoff`,
      ...["lifecycle", "turn", "result", "handoff"].map(
        (name) => `${was.chat}/app/port/${name}.go`,
      ),
    ],
    current: [`${now.chat}/infra/repos/handoff`, `${now.chat}/domain/handoff`],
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
    release: [`${was.task}/infra/repos/task`, `${was.task}/domain/task`],
    current: [`${now.task}/infra/repos/task`, `${now.task}/domain/task`],
  },
  "release-journal": {
    release: ["records", "journal", "rejection"].map(
      (name) => `${was.release}/infra/repos/${name}`,
    ),
    current: ["codec", "journal", "rejection"].map(
      (name) => `${now.release}/infra/repos/${name}`,
    ),
  },
  "update-records": {
    release: ["record", "records", "receipt", "intent", "cleanup"]
      .map((name) => `${desktop}/update/${name}.ts`)
      .concat(`${oldDesktop}/installed-adoption.ts`),
    current: ["record", "records", "receipt", "intent", "adoption"].map(
      (name) => `${desktop}/update/${name}.ts`,
    ),
  },
  "quit-receipt": {
    rewritten: true,
    release: [`${oldDesktop}/quit-receipt.ts`],
    current: [`${desktop}/quit/receipt.ts`, `${desktop}/quit/store.ts`],
  },
  profile: {
    release: [`${desktop}/bridge/profile-storage.ts`],
    // The engine writes the profile; the desktop reads it.
    current: [
      `${desktop}/bridge/release/storage.ts`,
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

// The exported fields of every struct that no JSON tag names: encoding/json
// writes them under their Go names.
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
        /^\s*((?:[A-Z]\w*\s*,\s*)*[A-Z]\w*)[ \t]+[^\s=:(][^`]*?(`[^`]*`)?\s*(\/\/.*)?$/u.exec(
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
  ).replace(/^\s*(\/\/|\/\*|\*).*$/gmu, "");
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
  return go ? named.concat(goFields(code)) : named;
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

// The domain packages a Go source takes types from. A codec stores the types of
// the domain it imports and of what that domain imports, so a package is read
// because it is imported, not because the table above names it. A port is an
// interface: a port file that declares a stored type is named in the table.
const imported =
  /"github\.com\/legrch\/farol\/((?:apps\/engine\/)?(?:modules\/\w+\/domain|(?:pkg\/)?kernel\/domain)[\w/]*)"/gu;
// The settings document is its own store, read from the files that validate it.
const settings = [was, now].map(
  ({ computer }) => `${computer}/domain/document`,
);

// The files one store is read from: the listed ones and every package they reach.
function sources(store, side, list, read) {
  const files = new Set();
  const queue = store[side].flatMap(list);
  while (queue.length) {
    const file = queue.shift();
    if (files.has(file) || !source.test(file) || test.test(file)) continue;
    files.add(file);
    if (store.names || !file.endsWith(".go")) continue;
    for (const [, directory] of read(file).matchAll(imported))
      if (!settings.includes(directory))
        queue.push(
          ...list(directory).filter(
            (found) => path.posix.dirname(found) === directory,
          ),
        );
  }
  return files;
}

/** Each store's words on one side, sorted, from a reader of that side. */
export function vocabulary(side, list, read) {
  const found = {};
  for (const [name, store] of Object.entries(stores)) {
    const all = new Set();
    for (const file of sources(store, side, list, read)) {
      const text = read(file);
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
    const now = new Set(current[name]);
    const named = (side) =>
      new Set((decided[name] ?? []).flatMap((entry) => entry[side] ?? []));
    const added = named("added");
    const gone = named("gone");
    const difference = {
      added: [...now].filter((word) => !before.has(word) && !added.has(word)),
      gone: stores[name].rewritten
        ? []
        : [...before].filter((word) => !now.has(word) && !gone.has(word)),
      // A decision about a word that no longer differs is removed.
      stale: [
        ...[...added].filter((word) => before.has(word) || !now.has(word)),
        ...[...gone].filter((word) => now.has(word) || !before.has(word)),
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
