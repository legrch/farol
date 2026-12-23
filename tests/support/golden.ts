import { readFileSync, writeFileSync } from "node:fs";
import { expect } from "vitest";

/**
 * A table that TypeScript generates from its own behaviour and Go replays
 * (`tests/fixtures/<name>.json`). The file is never written by hand: a run with
 * FAROL_WRITE_FIXTURES=1 records it, one row per line, and every other run
 * compares it with what the current TypeScript answers.
 */
export function expectGoldenTable(
  name: string,
  schema: string,
  cases: readonly Readonly<{ name: string }>[],
): void {
  const file = new URL(`../fixtures/${name}.json`, import.meta.url);
  const names = cases.map((row) => row.name);
  expect(new Set(names).size).toBe(names.length);
  if (process.env.FAROL_WRITE_FIXTURES === "1") {
    const rows = cases.map((row) => JSON.stringify(row)).join(",\n");
    writeFileSync(
      file,
      `{\n"schema": ${JSON.stringify(schema)},\n"cases": [\n${rows}\n]\n}\n`,
    );
  }
  expect(JSON.parse(readFileSync(file, "utf8"))).toEqual({
    schema,
    cases: JSON.parse(JSON.stringify(cases)) as unknown,
  });
}
