import fs from "node:fs";
import path from "node:path";

import { describe, expect, it } from "vitest";

import {
  SELECTABLE_SEGMENTS,
  createSelection,
  isSegmentSelected,
  resolveSelection,
} from "../../tooling/e2e-selection.mjs";

const e2eSource = fs.readFileSync(
  path.resolve("tests/e2e/preview.e2e.mjs"),
  "utf8",
);

const declared = SELECTABLE_SEGMENTS.map((segment) => segment.name);

describe("the E2E lane selector", () => {
  it("runs the whole lane when no selector is given", () => {
    expect(createSelection(["node", "preview.e2e.mjs", "--development"])).toBe(
      null,
    );
    for (const name of declared) {
      expect(isSegmentSelected(null, name)).toBe(true);
    }
  });

  it("selects a segment by its own name", () => {
    const selection = createSelection(["--only=fence-unreadable"]);
    expect(selection?.segments).toEqual(["fence-unreadable"]);
    expect(isSegmentSelected(selection, "fence-unreadable")).toBe(true);
    expect(isSegmentSelected(selection, "ordinary-startup")).toBe(false);
  });

  it("selects a segment by a case id it owns, exact or by prefix", () => {
    expect(createSelection(["--only=connector-start"])?.segments).toEqual([
      "fence-reconciled",
    ]);
    expect(
      createSelection(["--only=connector-start-admitted-when-fence-reconciled"])
        ?.segments,
    ).toEqual(["fence-reconciled"]);
  });

  it("accumulates several selectors and keeps every owning segment", () => {
    expect(
      createSelection(["--only=fence-unreadable,isolated-start"])?.segments,
    ).toEqual(["fence-unreadable", "legacy-start-order"]);
    expect(createSelection(["--only=isolated-start"])?.segments).toEqual([
      "legacy-start-order",
    ]);
  });

  it("refuses a selector that matches nothing rather than running empty", () => {
    expect(() => createSelection(["--only=no-such-case"])).toThrow(
      /E2E_UNKNOWN_SELECTION:no-such-case/u,
    );
    expect(() => createSelection(["--only=fence-unreadable,typo"])).toThrow(
      /E2E_UNKNOWN_SELECTION:typo/u,
    );
    expect(() => createSelection(["--only="])).toThrow(/E2E_EMPTY_SELECTION/u);
  });

  it("rejects invented suffixes and repeated selection options", () => {
    expect(() => createSelection(["--only=connector-start-typo"])).toThrow(
      /E2E_UNKNOWN_SELECTION/u,
    );
    expect(() =>
      createSelection(["--only=connector-start", "--only=typo"]),
    ).toThrow(/E2E_REPEATED_SELECTION/u);
  });

  it("refuses a gate that names an undeclared segment", () => {
    expect(() => isSegmentSelected(null, "not-a-segment")).toThrow(
      /E2E_UNDECLARED_SEGMENT:not-a-segment/u,
    );
  });

  it("declares each segment once, with at least one owned case family", () => {
    expect(new Set(declared).size).toBe(declared.length);
    for (const segment of SELECTABLE_SEGMENTS) {
      expect(segment.cases.length).toBeGreaterThan(0);
      for (const id of segment.cases)
        expect(e2eSource).toContain(`cases.push("${id}")`);
    }
  });

  it("keeps resolution independent of the order selectors arrive in", () => {
    const forward = resolveSelection(["fence-unreadable", "ordinary-startup"]);
    const backward = resolveSelection(["ordinary-startup", "fence-unreadable"]);
    expect(forward.segments).toEqual(backward.segments);
  });
});

describe("the runner's selection gates", () => {
  const gated = [
    ...e2eSource.matchAll(/segmentSelected\("([a-z0-9-]+)"\)/gu),
  ].map((match) => match[1]);

  // `legacy-start-order` is gated twice: around its two launches, and around
  // the quit-proof budget that counts their closes after the last of them.
  const expectedGateCount = new Map(declared.map((name) => [name, 1])).set(
    "legacy-start-order",
    2,
  );

  it("gates every declared segment, and nothing it has not declared", () => {
    expect([...new Set(gated)].sort()).toEqual([...declared].sort());
    for (const [name, count] of expectedGateCount) {
      expect(gated.filter((entry) => entry === name)).toHaveLength(count);
    }
  });

  it("keeps the quit-proof budget inside the segment that earns it", () => {
    // The budget must never be asserted in a run that deliberately skipped
    // the segment whose closes earn the proofs.
    const tail = e2eSource.slice(
      e2eSource.indexOf('if (segmentSelected("legacy-start-order")) {'),
    );
    expect(tail.slice(0, tail.indexOf("\n}\n"))).toContain(
      "E2E_QUIT_PROOF_INCOMPLETE",
    );
  });

  it("breaks out of a labelled segment instead of falling through", () => {
    for (const match of e2eSource.matchAll(
      /if \(!segmentSelected\("([a-z0-9-]+)"\)\) break ([A-Za-z0-9]+);/gu,
    )) {
      expect(e2eSource).toContain(`${match[2]}: `);
    }
  });

  it("records the selection where a crash cannot lose it", () => {
    // report.json is written at the very end; a run that throws first would
    // leave receipts that read exactly like a failed full lane.
    expect(e2eSource).toMatch(
      /input: \{[\s\S]*?\.\.\.\(selection \? \{ selection \} : \{\}\),/u,
    );
  });

  it("never reports a selected run as PASS", () => {
    expect(e2eSource).toMatch(
      /selectionActive\s*\?\s*"SELECTED"\s*:\s*"PASS"/u,
    );
  });

  it("does not let a selected run claim the lane's required cases", () => {
    expect(e2eSource).toMatch(
      /const missingRequiredCases = selectionActive\s*\?\s*\[\]\s*:\s*missingCases\(/u,
    );
  });
});
