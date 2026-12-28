import { describe, expect, it } from "vitest";
import { cleanupMarkerFor, DrainReport } from "./intent";

describe("the marker and the report", () => {
  it("fences a package with or without its operation copy", () => {
    expect(cleanupMarkerFor("/h")).toEqual({
      schema: "farol.update-package-cleanup/1",
      handle: "/h",
    });
    expect(Object.keys(cleanupMarkerFor("/h", "/r"))).toEqual([
      "schema",
      "handle",
      "operationRoot",
    ]);
  });
  it("parses the obligations report strictly", () => {
    const report = {
      drained: true,
      obligationCount: 0,
      unreadableCount: 0,
      changedCount: 0,
    };
    expect(DrainReport.parse(report)).toEqual(report);
    expect(DrainReport.safeParse({ ...report, extra: 1 }).success).toBe(false);
  });
});
