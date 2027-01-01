// Targeted repro for the ordinary end-to-end lane.
//
// `--only=<selector>[,<selector>…]` runs a subset of the lane's segments so a
// single journey can be re-driven against the real application without the
// whole lane.  A selector is either a segment name below or a case-id prefix
// one of the segments owns.
//
// Selection is a convenience for reproduction, never a way to shorten a
// qualifying run.  A selected run is reported as SELECTED: it is never PASS,
// so `evidence-eligibility` — which rejects every non-PASS outcome — can never
// bind it, and it can never stand in for a lane's required cases.
import assert from "node:assert/strict";

export const SELECTABLE_SEGMENTS = Object.freeze([
  Object.freeze({
    name: "ordinary-startup",
    cases: ["ordinary-launch-has-no-synthetic-tasks"],
  }),
  Object.freeze({
    name: "legacy-start-order",
    cases: [
      "isolated-start-order-legacy-then-next",
      "isolated-start-order-farol-then-legacy",
      "quit-terminates-exact-owned-processes",
    ],
  }),
  Object.freeze({
    name: "fence-unreadable",
    cases: ["start-held-by-unreadable-execution-fence"],
  }),
  Object.freeze({
    name: "fence-reconciled",
    cases: ["connector-start-admitted-when-fence-reconciled"],
  }),
]);

export const SELECTION_OPTION_PREFIX = "--only=";

// Select a segment by name or by the prefix of a case it owns.
export function resolveSelection(requested, segments = SELECTABLE_SEGMENTS) {
  const unique = [...new Set(requested)];
  assert.ok(unique.length > 0, "E2E_EMPTY_SELECTION");
  const selected = new Set();
  const unmatched = [];
  for (const selector of unique) {
    const hits = segments.filter(
      (segment) =>
        segment.name === selector ||
        segment.cases.some((owned) => owned.startsWith(selector)),
    );
    if (hits.length === 0) unmatched.push(selector);
    for (const hit of hits) selected.add(hit.name);
  }
  assert.deepEqual(
    unmatched,
    [],
    `E2E_UNKNOWN_SELECTION:${unmatched.join(",")}`,
  );
  return Object.freeze({
    requested: Object.freeze(unique),
    segments: Object.freeze([...selected].sort()),
  });
}

export function createSelection(argv, segments = SELECTABLE_SEGMENTS) {
  const options = argv.filter((value) =>
    value.startsWith(SELECTION_OPTION_PREFIX),
  );
  assert.ok(options.length <= 1, "E2E_REPEATED_SELECTION");
  const [raw] = options;
  if (raw === undefined) return null;
  return resolveSelection(
    raw
      .slice(SELECTION_OPTION_PREFIX.length)
      .split(",")
      .map((value) => value.trim())
      .filter((value) => value.length > 0),
    segments,
  );
}

// Every gate in the runner names a segment declared above, so a typo in a gate
// is a startup failure rather than a silently skipped journey.
export function isSegmentSelected(
  selection,
  name,
  segments = SELECTABLE_SEGMENTS,
) {
  assert.ok(
    segments.some((segment) => segment.name === name),
    `E2E_UNDECLARED_SEGMENT:${name}`,
  );
  return selection === null || selection.segments.includes(name);
}
