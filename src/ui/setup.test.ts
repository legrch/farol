import { describe, expect, it } from "vitest";

import {
  connectorStartPrerequisite,
  computerVerificationStale,
  localHostContractVerified,
  readinessDetail,
  readinessLabel,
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

// The label and the state must never disagree. Both of these situations used
// to read "Verified": an attempt that ended with an unknown outcome on a
// route that had been verified before, and a verification the current setup
// has outgrown. Each is the state model being contradicted by the sentence
// printed next to it.
describe("what the owner reads beside a route's state", () => {
  const verified = {
    ...readiness,
    needsAction: null,
    verified: verifiedRecord,
  };

  it("never calls an unknown outcome verified, whatever was proven before", () => {
    const unknown = { ...verified, outcomeUnknown: true };
    expect(routeReadiness(unknown)).toBe("outcome-unknown");
    expect(readinessLabel(unknown)).toBe("Outcome unknown");
    expect(readinessDetail(unknown)).toContain("unknown outcome");
    // The earlier proof is still mentioned, but as something that does not
    // describe this attempt — never as the attempt's own result.
    expect(readinessDetail(unknown)).toContain("does not describe it");
  });

  it("says so even when nothing was ever verified", () => {
    const unknown = { ...readiness, outcomeUnknown: true };
    expect(readinessLabel(unknown)).toBe("Outcome unknown");
    expect(readinessDetail(unknown)).toBe(
      "The last attempt ended with an unknown outcome.",
    );
  });

  it("agrees with the amber state when a verification has gone stale", () => {
    expect(routeReadiness(verified, { stale: true })).toBe("action-required");
    expect(readinessLabel(verified, { stale: true })).toBe("Verify again");
    expect(readinessDetail(verified, { stale: true })).toContain(
      "no longer matches",
    );
  });

  it("still reads verified when the verification is current", () => {
    expect(routeReadiness(verified)).toBe("ready");
    expect(readinessLabel(verified)).toBe("Verified");
    expect(readinessDetail(verified)).toMatch(/^Verified /u);
  });

  it("keeps every label in step with the state for the remaining routes", () => {
    const cases = [
      [blank, {}, "not-configured", "Needs action"],
      [readiness, {}, "action-required", "Needs action"],
      [
        { ...readiness, needsAction: null, unavailable: "No host." },
        {},
        "failed",
        "Unavailable",
      ],
      [
        { ...readiness, needsAction: null, reachable: "unreachable" as const },
        {},
        "failed",
        "Unreachable",
      ],
      [
        { ...blank, reachable: "reachable" as const },
        {},
        "action-required",
        "Reachable · verify",
      ],
      [
        { ...blank, configured: true },
        {},
        "action-required",
        "Configured · verify",
      ],
    ] as const;
    for (const [record, options, state, label] of cases) {
      expect(routeReadiness(record, options)).toBe(state);
      expect(readinessLabel(record, options)).toBe(label);
    }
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

// File access is optional; only connection prerequisites govern Start.
describe("why the connection cannot start yet", () => {
  const ready = {
    tunnelClient: { version: "1.2.3" },
    tunnelId: "tunnel_abc",
    credential: "stored" as const,
    runtime: null,
  };

  it("has nothing left to say once every prerequisite is met", () => {
    expect(connectorStartPrerequisite(ready, false)).toBeNull();
  });

  it("names the earliest unmet prerequisite, in the order the owner meets them", () => {
    expect(
      connectorStartPrerequisite({ ...ready, tunnelClient: null }, false),
    ).toBe("Choose the tunnel client first.");
    expect(
      connectorStartPrerequisite({ ...ready, tunnelId: null }, false),
    ).toBe("Enter the tunnel ID and save the route first.");
    expect(
      connectorStartPrerequisite({ ...ready, credential: "missing" }, false),
    ).toBe("Save the runtime key for this tunnel first.");
  });

  it("explains a running connector rather than a missing prerequisite", () => {
    expect(
      connectorStartPrerequisite(
        { ...ready, runtime: { state: "ready" } },
        false,
      ),
    ).toBe("The connector is already running.");
  });

  it("lets a running connector be pressed while its attachment is unchecked", () => {
    expect(
      connectorStartPrerequisite(
        { ...ready, runtime: { state: "ready" } },
        true,
      ),
    ).toBeNull();
  });

  it("lets an outcome-unknown runtime be repaired", () => {
    expect(
      connectorStartPrerequisite(
        { ...ready, runtime: { state: "outcome_unknown" } },
        false,
      ),
    ).toBeNull();
  });
});

