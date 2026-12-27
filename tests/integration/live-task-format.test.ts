import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { activationObligations } from "../../apps/desktop/update/obligations";

// What the TypeScript reader of `live-tasks.json` that stayed, the promotion
// reader, says about the corpus the Go owner is held to. The corpus is plain
// JSON that both languages read; it describes its own fields, and its `store`
// and `restore` expectations are the Go registry's tests. An expectation in it
// changes only when the format or a reader is meant to.

type Verdict = Readonly<{
  obligations: Readonly<{ owes: string[] }> | Readonly<{ refused: string }>;
}>;
type Case = Verdict &
  Readonly<{
    name: string;
    text?: string;
    base64?: string;
    padTo?: number;
  }>;

const corpus = JSON.parse(
  await fs.readFile(
    new URL("../fixtures/live-task-registry-corpus.json", import.meta.url),
    "utf8",
  ),
) as { cases: Case[]; offline: Case[] };

const roots: string[] = [];

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function profile() {
  const userData = await fs.mkdtemp(path.join(os.tmpdir(), "farol-format-"));
  roots.push(userData);
  const root = path.join(userData, "farol-state", "live-tasks");
  await fs.mkdir(root, { recursive: true, mode: 0o700 });
  return { userData, root, file: path.join(root, "live-tasks.json") };
}

function input(value: Case): Buffer {
  const bytes =
    value.base64 === undefined
      ? Buffer.from(value.text!, "utf8")
      : Buffer.from(value.base64, "base64");
  return value.padTo === undefined
    ? bytes
    : Buffer.concat([Buffer.alloc(value.padTo - bytes.length, " "), bytes]);
}

async function read(value: Case): Promise<Verdict["obligations"]> {
  const { userData, file } = await profile();
  await fs.writeFile(file, input(value), { mode: 0o600 });

  const report = await activationObligations(userData);
  const [unreadable] = report.unreadable;
  if (unreadable !== undefined) expect(report.drained).toBe(false);
  return unreadable === undefined
    ? { owes: [...report.obligations] }
    : { refused: unreadable.replace("live-tasks:", "") };
}

describe("live-tasks.json corpus", () => {
  it("holds every case, in strings a reader in any language can decode", () => {
    expect(corpus.cases).toHaveLength(203);
    expect(new Set(corpus.cases.map(({ name }) => name)).size).toBe(203);
    expect(JSON.stringify(corpus)).not.toMatch(
      /(?<!\\)\\ud[89a-f][0-9a-f]{2}/u,
    );
  });

  it.each(
    [...corpus.cases, ...corpus.offline].map(
      (value) => [value.name, value] as const,
    ),
  )("%s", async (_name, value) => {
    expect(await read(value)).toEqual(value.obligations);
  });
});
