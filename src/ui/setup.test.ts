import { describe, expect, it } from "vitest";

import {
  computerVerificationStale,
  routeReadiness,
  setupStepStale,
  } from "./setup";

const readiness = {
  visited: true,
  skipped: false,
  configured: true,
  reachable: "unknown" as const,
  verified: null,
  needsAction: "Anything the copy says today.",
  unavailable: null,
  outcomeUnknown: false,
};

const blank = {
  visited: false,
  skipped: false,
  configured: false,
  reachable: "unknown" as const,
  verified: null,
  needsAction: null,
  unavailable: null,
  outcomeUnknown: false,
};

const verifiedRecord = {
  profile: "computer.local.read/1",
  configRevision: 1,
  workspaceId: null,
  runtimeGeneration: "runtime",
  buildId: "a".repeat(64),
  protocol: "readonly-workspace/1",
  verifiedAt: "2026-01-01T00:00:00.000Z",
};

describe("setup presentation", () => {
            // UX34-03/04: one pure function is the single source of truth for whether
  // a route can be used right now. The header, New task control, Setup
  // checklist and Settings each call this instead of inlining their own
  // predicate, so they cannot silently drift out of agreement again.
  describe("routeReadiness", () => {
    it("reports an untouched route as not-configured", () => {
      expect(routeReadiness(blank)).toBe("not-configured");
    });

    it("reports a reachable-but-unverified route as action-required", () => {
      expect(routeReadiness({ ...blank, reachable: "reachable" })).toBe(
        "action-required",
      );
    });

    it("reports a configured-but-unverified route as action-required", () => {
      expect(routeReadiness({ ...blank, configured: true })).toBe(
        "action-required",
      );
    });

    it("reports an explicit needsAction as action-required even before configured/reachable flip", () => {
      expect(
        routeReadiness({ ...blank, needsAction: "Do the one required thing." }),
      ).toBe("action-required");
    });

    it("reports a verified route as ready", () => {
      expect(routeReadiness({ ...blank, verified: verifiedRecord })).toBe(
        "ready",
      );
    });

    it("reports a stale verification as action-required, never ready or not-configured", () => {
      expect(
        routeReadiness({ ...blank, verified: verifiedRecord }, { stale: true }),
      ).toBe("action-required");
    });

    it("reports unavailable as failed even when previously configured", () => {
      expect(
        routeReadiness({
          ...blank,
          configured: true,
          unavailable: "The route could not be reached.",
        }),
      ).toBe("failed");
    });

    it("reports an unreachable route as failed", () => {
      expect(routeReadiness({ ...blank, reachable: "unreachable" })).toBe(
        "failed",
      );
    });

    it("reports outcomeUnknown as outcome-unknown even when otherwise verified", () => {
      expect(
        routeReadiness({
          ...blank,
          verified: verifiedRecord,
          outcomeUnknown: true,
        }),
      ).toBe("outcome-unknown");
    });

    it("reports checking whenever an operation is explicitly in flight, overriding every other field", () => {
      expect(
        routeReadiness(
          { ...blank, verified: verifiedRecord, outcomeUnknown: true },
          { checking: true },
        ),
      ).toBe("checking");
    });
  });

  });

// Setup and Settings must answer this from the same place. Settings computed
// it, Setup did not ask at all, so an outgrown verification showed amber in
// one surface and "Verified" with a completed progress dot in the other.
describe("one definition of a stale Computer verification", () => {
  const workspace = {
    workspaceId: "workspace-1",
    label: "Workspace",
    root: "/tmp/workspace",
    access: "read" as const,
    excludedPaths: [] as string[],
  };
  const verifiedHere = {
    ...verifiedRecord,
    workspaceId: workspace.workspaceId,
    configRevision: 7,
  };
  const computer = { ...readiness, needsAction: null, verified: verifiedHere };

  it("is not stale while the workspace and the generation both still match", () => {
    expect(computerVerificationStale(computer, [workspace], 7)).toBe(false);
  });

  it("accepts an explicitly verified workspace regardless of list order", () => {
    const home = { ...workspace, workspaceId: "home", root: "/Users/ac" };
    expect(computerVerificationStale(computer, [home, workspace], 7)).toBe(
      false,
    );
  });

  it("is stale once the config generation has moved on", () => {
    expect(computerVerificationStale(computer, [workspace], 8)).toBe(true);
  });

  it("is stale when the verification names a different workspace", () => {
    expect(
      computerVerificationStale(
        computer,
        [{ ...workspace, workspaceId: "other" }],
        7,
      ),
    ).toBe(true);
  });

  it("is stale when the previously verified workspace was removed", () => {
    expect(computerVerificationStale(computer, [], 7)).toBe(true);
  });

  it("answers false, never undefined, for a step that has no staleness", () => {
    const settings = {
      setup: { computer },
      computer: { workspaces: [workspace], generation: 8 },
    } as unknown as Parameters<typeof setupStepStale>[0];
    expect(setupStepStale(settings, "computer")).toBe(true);
    for (const stepId of ["chatgpt", "connect", "hosts", "verify"]) {
      expect(setupStepStale(settings, stepId)).toBe(false);
    }
  });
});

