import fs from "node:fs/promises";
import { describe, expect, it } from "vitest";
const corpus = JSON.parse(
  await fs.readFile(
    new URL("../fixtures/live-task-registry-corpus.json", import.meta.url),
    "utf8",
  ),
) as { cases: { name: string }[] };

describe("live-tasks.json corpus", () => {
  it("holds every case, in strings a reader in any language can decode", () => {
    expect(corpus.cases).toHaveLength(203);
    expect(new Set(corpus.cases.map(({ name }) => name)).size).toBe(203);
    expect(JSON.stringify(corpus)).not.toMatch(
      /(?<!\\)\\ud[89a-f][0-9a-f]{2}/u,
    );
  });
});
