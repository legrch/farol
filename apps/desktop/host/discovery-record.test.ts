import fs from "node:fs/promises";
import path from "node:path";
import { expect, it } from "vitest";
import {
  discoverExecutables,
  type CodesignInspection,
  type HashOutcome,
} from "./discovery";

// Records what the desktop's Codex discovery decides, so that the Go owner can
// replay the same decisions. Run once before the TypeScript rules are removed.

type Node = Readonly<{
  kind: "link" | "file" | "directory";
  to?: string;
  fails?: "loop" | "error";
}>;
type Scenario = Readonly<{
  name: string;
  arch?: string;
  nodes?: Record<string, Node>;
  listings?: Record<string, readonly string[]>;
  files?: Record<string, readonly HashOutcome[]>;
  signatures?: Record<string, CodesignInspection | "error">;
}>;

const home = "/home/owner";
const chatgpt = "/Applications/ChatGPT.app/Contents/Resources/codex";
const codex = "/Applications/Codex.app/Contents/Resources/codex";
const brew = "/opt/homebrew/bin/codex";
const local = "/usr/local/bin/codex";
const nvm = `${home}/.nvm/versions/node`;
const vendored = (version: string, x64 = false) =>
  `${nvm}/${version}/lib/node_modules/@openai/codex/node_modules/@openai/codex-darwin-${x64 ? "x64" : "arm64"}/vendor/${x64 ? "x86_64" : "aarch64"}-apple-darwin/bin/codex`;

const digest = (letter: string) => letter.repeat(64);
const ok = (letter: string, bytes = 42): HashOutcome => ({
  ok: true,
  bytes,
  sha256: digest(letter),
});
const link = (to: string): Node => ({ kind: "link", to });
const openai: CodesignInspection = {
  verified: true,
  trustedOpenAI: true,
  teamIdentifier: "2DC432GLL2",
};
const other: CodesignInspection = {
  verified: true,
  trustedOpenAI: false,
  teamIdentifier: "OTHERTEAM1",
};
const unsigned: CodesignInspection = { verified: false, trustedOpenAI: false };

const one = (
  name: string,
  hashes: readonly HashOutcome[],
  signature: CodesignInspection | "error",
): Scenario => ({
  name,
  nodes: { [brew]: link("/c/one") },
  files: { "/c/one": hashes },
  signatures: { "/c/one": signature },
});

function scenarios(): readonly Scenario[] {
  const all: Scenario[] = [
    { name: "nothing arm64" },
    { name: "nothing x64", arch: "x64" },
    { name: "nothing other arch", arch: "riscv64" },
    {
      name: "directory, loop and unresolvable names",
      nodes: {
        [chatgpt]: { kind: "directory" },
        [codex]: { kind: "link", fails: "loop" },
        [brew]: { kind: "link", fails: "error" },
      },
    },
    one("signature unavailable", [ok("a"), ok("a")], "error"),
    one("changed digest", [ok("a"), ok("b")], openai),
    one("changed size", [ok("a", 42), ok("a", 43)], openai),
    one(
      "lost after signature",
      [ok("a"), { ok: false, reason: "unreadable" }],
      openai,
    ),
    one(
      "writable after signature",
      [ok("a"), { ok: false, reason: "world-or-group-writable", bytes: 42 }],
      openai,
    ),
  ];
  for (const reason of [
    "not-a-regular-file",
    "world-or-group-writable",
    "wrong-owner",
    "oversize",
    "unreadable",
  ] as const)
    all.push(
      one(
        `refused ${reason}`,
        [
          {
            ok: false,
            reason,
            ...(reason === "oversize" ? { bytes: 999_999_999_999 } : {}),
            ...(reason === "world-or-group-writable" ? { bytes: 42 } : {}),
          },
        ],
        openai,
      ),
    );
  for (const verified of [true, false])
    for (const trustedOpenAI of [true, false])
      for (const teamIdentifier of [undefined, "2DC432GLL2", "OTHERTEAM1"])
        all.push(
          one(
            `signature verified=${verified} trusted=${trustedOpenAI} team=${teamIdentifier ?? "none"}`,
            [ok("a"), ok("a")],
            {
              verified,
              trustedOpenAI,
              ...(teamIdentifier ? { teamIdentifier } : {}),
            },
          ),
        );
  all.push(
    {
      name: "one file behind two names",
      nodes: { [chatgpt]: link("/c/a"), [codex]: link("/c/a") },
      files: { "/c/a": [ok("a"), ok("a"), ok("a"), ok("a")] },
      signatures: { "/c/a": openai },
    },
    {
      name: "identical copies keep the first",
      nodes: { [chatgpt]: link("/c/a"), [brew]: link("/c/b") },
      files: { "/c/a": [ok("a"), ok("a")], "/c/b": [ok("a"), ok("a")] },
      signatures: { "/c/a": openai, "/c/b": openai },
    },
    {
      name: "identical copies keep the strongest",
      nodes: { [chatgpt]: link("/c/a"), [brew]: link("/c/b") },
      files: { "/c/a": [ok("a"), ok("a")], "/c/b": [ok("a"), ok("a")] },
      signatures: { "/c/a": unsigned, "/c/b": openai },
    },
    {
      name: "one refused file behind two names",
      nodes: { [chatgpt]: link("/c/a"), [codex]: link("/c/a") },
      files: {
        "/c/a": [
          { ok: false, reason: "wrong-owner" },
          { ok: false, reason: "wrong-owner" },
        ],
      },
    },
    {
      name: "a changed file and a good copy of its new bytes",
      nodes: { [chatgpt]: link("/c/a"), [brew]: link("/c/b") },
      files: { "/c/a": [ok("a"), ok("b")], "/c/b": [ok("b"), ok("b")] },
      signatures: { "/c/a": openai, "/c/b": other },
    },
    {
      name: "order by verdict",
      nodes: {
        [chatgpt]: { kind: "directory" },
        [codex]: link("/c/other"),
        [brew]: link("/c/openai"),
        [local]: link("/c/unsigned"),
      },
      files: {
        "/c/other": [ok("a"), ok("a")],
        "/c/openai": [ok("b"), ok("b")],
        "/c/unsigned": [ok("c"), ok("c")],
      },
      signatures: {
        "/c/other": other,
        "/c/openai": openai,
        "/c/unsigned": unsigned,
      },
    },
  );
  for (const x64 of [false, true])
    all.push({
      name: `npm versions ${x64 ? "x64" : "arm64"}`,
      arch: x64 ? "x64" : "arm64",
      listings: {
        [nvm]: [".DS_Store", "v22.19.0", "v18.0.0", "system", "v9.0.0"],
      },
      nodes: {
        [vendored("v22.19.0", x64)]: { kind: "file", to: "/c/new" },
        [vendored("v18.0.0", x64)]: { kind: "file", to: "/c/old" },
      },
      files: {
        "/c/new": [ok("a"), ok("a")],
        "/c/old": [ok("b"), ok("b")],
      },
      signatures: { "/c/new": openai, "/c/old": openai },
    });
  return all;
}

async function decide(scenario: Scenario) {
  const nodes = scenario.nodes ?? {};
  const left = new Map(
    Object.entries(scenario.files ?? {}).map(([name, list]) => [
      name,
      [...list],
    ]),
  );
  const absent = () => Object.assign(new Error("ENOENT"), { code: "ENOENT" });
  return discoverExecutables("codex", {
    home,
    arch: scenario.arch ?? "arm64",
    fs: {
      async lstat(name) {
        const node = nodes[name];
        if (!node) throw absent();
        return {
          isFile: () => node.kind === "file",
          isSymbolicLink: () => node.kind === "link",
          isDirectory: () => node.kind === "directory",
        };
      },
      async realpath(name) {
        const node = nodes[name]!;
        if (node.fails)
          throw Object.assign(new Error("no"), {
            code: node.fails === "loop" ? "ELOOP" : "EACCES",
          });
        return node.to ?? name;
      },
      async readdir(name) {
        const entries = scenario.listings?.[name];
        if (!entries) throw absent();
        return entries;
      },
    },
    hash: async (name) => {
      const next = left.get(name)?.shift();
      if (!next) throw new Error(`no hash for ${name}`);
      return next;
    },
    codesign: {
      async verifyAndInspect(name) {
        const signature = scenario.signatures?.[name];
        if (!signature || signature === "error") throw new Error("codesign");
        return signature;
      },
    },
  });
}

it("records the discovery decisions", async () => {
  const recorded = [];
  for (const scenario of scenarios())
    recorded.push({ ...scenario, expect: await decide(scenario) });
  const target = path.join(
    import.meta.dirname,
    "../../../modules/task/app/services/discover/testdata/decisions.json",
  );
  await fs.writeFile(
    target,
    `${JSON.stringify({ home, scenarios: recorded })}\n`,
  );
  expect(recorded.length).toBeGreaterThan(30);
});
