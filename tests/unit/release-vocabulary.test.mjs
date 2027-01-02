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

// A dropped source would pass the comparison in silence.
it.each([
  ["computer-access", "withdrawIntent"],
  ["computer-access", "stopEffectId"],
  ["computer-journal", "unverified"],
  ["chat-lifecycle", "Quiescence"],
  ["chat-lifecycle", "OutstandingCallID"],
])("reads the stored word of %s %s", (store, word) => {
  expect(current[store]).toContain(word);
});

// Edits that once passed: each changes what a store holds through a type its
// codec imports, or through a field no tag names.
it.each([
  [
    "computer-access",
    "apps/engine/modules/computer/infra/repos/access/internal/document/journal.go",
    'json:"withdrawIntent,omitempty"',
    'json:"aNewMember,omitempty"',
  ],
  [
    "computer-access",
    "apps/engine/modules/computer/infra/repos/access/internal/document/ledger.go",
    'json:"stopEffectId"',
    'json:"aNewMember"',
  ],
  [
    "computer-journal",
    "apps/engine/modules/computer/domain/process/observation.go",
    'Cleanup = "unverified"',
    'Cleanup = "aNewMember"',
  ],
  [
    "chat-lifecycle",
    "apps/engine/modules/chat/infra/repos/lifecycle/codec.go",
    "type entryRecord struct {",
    "type entryRecord struct {\n\tANewMember bool",
  ],
  [
    "chat-lifecycle",
    "apps/engine/modules/chat/domain/turn/snapshot.go",
    "type Snapshot struct {",
    'type Snapshot struct {\n\tAdded string `json:"aNewMember"`',
  ],
  // An embedded pointer: the comment pattern once took its line for a comment.
  [
    "chat-lifecycle",
    "apps/engine/modules/chat/domain/turn/snapshot.go",
    "type Snapshot struct {",
    "type extra struct {\n\tANewMember string\n}\n\ntype Snapshot struct {\n\t*extra",
  ],
  [
    "computer-journal",
    "apps/engine/modules/computer/infra/repos/mutation/internal/document/codec.go",
    "package document",
    'package document\nvar _ = "aNewMember"',
  ],
])("reports a change of %s made in %s", (store, file, from, to) => {
  let edits = 0;
  const changed = currentVocabulary((found, text) => {
    if (found !== file || !text.includes(from)) return text;
    edits++;
    return text.replace(from, to);
  });
  // The edit found its place, or the test proves nothing.
  expect(edits).toBeGreaterThan(0);
  expect(
    undecided(release.stores, changed, decided)[store]?.added ?? [],
  ).toContainEqual(expect.stringMatching(/^(a|A)NewMember$/u));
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

// A codec's package is not its store: a word beside the stored types is not read.
it("reads only the declarations a codec reaches", () => {
  const file = "apps/engine/modules/computer/domain/process/observation.go";
  const changed = currentVocabulary((found, text) =>
    found === file
      ? `${text}\ntype unreached struct{ ANewMember string }\n`
      : text,
  );
  expect(changed["computer-journal"]).toEqual(current["computer-journal"]);
});

// A field of params is no stored word; the same field in a record is one.
it("leaves out the fields of a repository method's params", () => {
  const port = "apps/engine/modules/task/app/ports/repo/task.go";
  const grown = (type) =>
    currentVocabulary((file, text) =>
      file === port
        ? text.replace(
            `type ${type} struct {`,
            `type ${type} struct {\n\tANewMember string`,
          )
        : text,
    )["task-journal"];
  expect(grown("ProgressParams")).not.toContain("ANewMember");
  expect(grown("OperationRecord")).toContain("ANewMember");
});

// Computer's repositories store rows of their own, so a field its domain gains is
// no stored word. One the release knew under its Go name is not lost either.
it("tells a field of Computer's domain from a stored word", () => {
  const file = "apps/engine/modules/computer/domain/journal/request.go";
  const changed = currentVocabulary((found, text) =>
    found === file
      ? text.replace(
          "type StopRequest struct {",
          "type StopRequest struct {\n\tANewMember string",
        )
      : text,
  );
  expect(changed["computer-access"]).toContain("ANewMember?");
  expect(undecided(release.stores, changed, decided)).toEqual({});
});

// A result says what a method answers, and its fields are no stored words either.
it("leaves out the fields of a repository method's result", () => {
  const port = "apps/engine/modules/computer/app/ports/repo/fence.go";
  const grown = currentVocabulary((file, text) =>
    file === port
      ? text.replace(
          "type InspectResult struct {",
          "type InspectResult struct {\n\tANewMember string",
        )
      : text,
  );
  expect(grown["computer-fence"]).toEqual(current["computer-fence"]);
});

it("reads the exported fields no JSON tag names", () => {
  const go = [
    "type a struct {",
    "\tBinding      turn.TurnBinding",
    "\tBefore, After turn.Snapshot",
    '\tOmitted      string `json:",omitzero"`',
    '\tRenamed      string `json:"renamed"`',
    '\tLeft         string `json:"-"`',
    "\thidden       string",
    "\tturn.Embedded",
    "\tNested       []struct {",
    "\t\tInner int",
    "\t}",
    "}",
    "var b struct{ One, Two int }",
  ].join("\n");
  expect([...new Set(words("a.go", go))].sort()).toEqual(
    [
      "After",
      "Before",
      "Binding",
      "Inner",
      "Nested",
      "Omitted",
      "One",
      "Two",
      "renamed",
    ].sort(),
  );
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
