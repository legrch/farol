import fs from "node:fs";
import { expect, it } from "vitest";
import {
  currentVocabulary,
  decisions,
  releaseTable,
  stores,
  undecided,
  words,
} from "../../tooling/release-vocabulary.mjs";

const read = (file) => JSON.parse(fs.readFileSync(file, "utf8"));
const release = read(releaseTable);
const decided = read(decisions);
const current = currentVocabulary();

// An update can be rolled back, so what this build may write is compared with
// what the last release knows. A new code, state, field or file name fails here
// until tests/fixtures/release-vocabulary/decided.json says why going back over
// it is safe, or the word is not written before the release after this one.
it("holds no word the last release does not know, unless it is decided", () => {
  expect(undecided(release.stores, current, decided)).toEqual({});
});

it("has the last release's words of every store", () => {
  expect(Object.keys(release.stores)).toEqual(Object.keys(stores));
});

it("says why for every decision", () => {
  for (const entry of Object.values(decided).flat())
    expect(entry.why).toMatch(/\S.*\./u);
});

it("reports a new word, and a lost one where both sides are compared", () => {
  const changed = {
    ...current,
    "computer-journal": [
      ...current["computer-journal"].filter((word) => word !== "prepared"),
      "WORKSPACE_A_NEW_CODE",
    ],
  };
  expect(undecided(release.stores, changed, decided)).toEqual({
    "computer-journal": {
      added: ["WORKSPACE_A_NEW_CODE"],
      gone: ["prepared"],
      stale: [],
    },
  });
});

it("reads codes, fields and listed words of a source", () => {
  const go = [
    'import "not/a/word"',
    '// "nor_in_a_comment"',
    'var codes = []string{"WORKSPACE_A_CODE"}',
    'type record struct { Field string `json:"aField,omitempty"` }',
    'const text = "{\\"aMember\\": 1}"',
    "const list = `",
    "chat.turn",
    "`",
  ].join("\n");
  expect(words("a.go", go)).toEqual(
    expect.arrayContaining([
      "WORKSPACE_A_CODE",
      "aField",
      "aMember",
      "chat.turn",
    ]),
  );
  expect(words("a.go", go)).not.toContain("not/a/word");
  expect(words("a.go", go)).not.toContain("nor_in_a_comment");
  expect(
    words("a.ts", 'z.strictObject({\n  aField: z.literal("a-state"),\n});'),
  ).toEqual(expect.arrayContaining(["aField", "a-state"]));
});
