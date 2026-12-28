import { describe, expect, it } from "vitest";
import {
  applyEntryRefusal,
  applyUnsettledCode,
  classifyPackageVerification,
  confirmationStale,
  increasingRelease,
  prepareFailureHandoff,
  quitDeadlineExpired,
  quitFailureHandoff,
  quitTimerDelayMs,
  verificationHandoff,
  verificationRefusalCode,
} from "./stage";

describe("increasingRelease", () => {
  it.each([
    [1, "11", "10", true],
    [1, "10", "10", false],
    [1, "9", "10", false],
    [0, "11", "10", false],
    [-1, "11", "10", false],
    [null, "11", "10", false],
  ])("order %s build %s over %s is %s", (order, next, now, expected) => {
    expect(increasingRelease(order, next, now)).toBe(expected);
  });

  it("compares build numbers beyond the safe integer range", () => {
    expect(increasingRelease(1, "9007199254740993", "9007199254740992")).toBe(
      true,
    );
  });
});

describe("package verification", () => {
  const cases: Array<
    [
      string,
      { ok: boolean; certainty?: string; reason?: string },
      boolean,
      "verified" | "outcome_unknown" | "capacity" | "disk_full" | "invalid",
    ]
  > = [
    ["clean and matching", { ok: true }, true, "verified"],
    ["clean but a different release", { ok: true }, false, "invalid"],
    ["known failure", { ok: false, certainty: "known" }, false, "invalid"],
    [
      "unknown certainty",
      { ok: false, certainty: "unknown" },
      false,
      "outcome_unknown",
    ],
    [
      "unknown certainty with capacity reason",
      { ok: false, certainty: "unknown", reason: "stage_capacity" },
      false,
      "outcome_unknown",
    ],
    [
      "known capacity",
      { ok: false, certainty: "known", reason: "stage_capacity" },
      false,
      "capacity",
    ],
    [
      "capacity without certainty",
      { ok: false, reason: "stage_capacity" },
      false,
      "capacity",
    ],
    [
      "a full disk",
      { ok: false, certainty: "known", reason: "disk_full" },
      false,
      "disk_full",
    ],
    [
      "other reason",
      { ok: false, reason: "invalid_package" },
      false,
      "invalid",
    ],
    [
      "failed check that claims a match",
      { ok: false, certainty: "known" },
      true,
      "invalid",
    ],
  ];
  it.each(cases)("%s", (_name, check, matches, expected) => {
    expect(classifyPackageVerification(check, matches)).toBe(expected);
  });

  it("maps each refusal to its code and handoff status", () => {
    expect(verificationRefusalCode("outcome_unknown")).toBe(
      "UPDATE_STAGING_OUTCOME_UNKNOWN",
    );
    expect(verificationRefusalCode("capacity")).toBe(
      "UPDATE_VERIFICATION_RECOVERY_REQUIRED",
    );
    expect(verificationRefusalCode("disk_full")).toBe("UPDATE_DISK_FULL");
    expect(verificationRefusalCode("invalid")).toBe(
      "UPDATE_RETAINED_PACKAGE_INVALID",
    );
    expect(verificationHandoff("outcome_unknown")).toEqual({
      status: "unknown",
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    expect(verificationHandoff("capacity")).toEqual({
      status: "blocked",
      code: "UPDATE_VERIFICATION_RECOVERY_REQUIRED",
    });
    expect(verificationHandoff("invalid")).toEqual({
      status: "blocked",
      code: "UPDATE_RETAINED_PACKAGE_INVALID",
    });
  });

  it("never reports a verified package as a success code", () => {
    expect(verificationRefusalCode("verified")).toBe(
      "UPDATE_RETAINED_PACKAGE_INVALID",
    );
    expect(verificationHandoff("verified").status).toBe("blocked");
  });
});

describe("apply entry", () => {
  const ready = {
    releaseUnconfirmed: false,
    admissionHeld: false,
    retainedOperation: false,
    retainedPreparation: false,
    packageReady: true,
    goCoreRequired: false,
  };
  it("proceeds when nothing refuses", () => {
    expect(applyEntryRefusal(ready)).toBeNull();
  });
  it.each([
    [
      "an unconfirmed browser release",
      { releaseUnconfirmed: true },
      { status: "blocked", code: "UPDATE_BROWSER_RELEASE_UNCONFIRMED" },
    ],
    [
      "a held admission",
      { admissionHeld: true },
      { status: "unknown", code: "UPDATE_HANDOFF_UNRECONCILED" },
    ],
    [
      "a retained operation",
      { retainedOperation: true },
      { status: "unknown", code: "UPDATE_HANDOFF_UNRECONCILED" },
    ],
    [
      "a retained preparation",
      { retainedPreparation: true },
      { status: "unknown", code: "UPDATE_HANDOFF_UNRECONCILED" },
    ],
    [
      "no ready package",
      { packageReady: false },
      { status: "blocked", code: "UPDATE_PACKAGE_NOT_READY" },
    ],
    [
      "a build without its Go core",
      { goCoreRequired: true },
      { status: "blocked", code: "UPDATE_HELPER_GO_CORE_REQUIRED" },
    ],
  ])("refuses with %s", (_name, change, expected) => {
    expect(applyEntryRefusal({ ...ready, ...change })).toEqual(expected);
  });

  it("keeps the order of the checks", () => {
    const all = {
      releaseUnconfirmed: true,
      admissionHeld: true,
      retainedOperation: true,
      retainedPreparation: true,
      packageReady: false,
      goCoreRequired: true,
    };
    expect(applyEntryRefusal(all)?.code).toBe(
      "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
    );
    expect(applyEntryRefusal({ ...all, releaseUnconfirmed: false })?.code).toBe(
      "UPDATE_HANDOFF_UNRECONCILED",
    );
    expect(
      applyEntryRefusal({
        ...all,
        releaseUnconfirmed: false,
        admissionHeld: false,
        retainedOperation: false,
        retainedPreparation: false,
      })?.code,
    ).toBe("UPDATE_PACKAGE_NOT_READY");
    expect(
      applyEntryRefusal({
        ...all,
        releaseUnconfirmed: false,
        admissionHeld: false,
        retainedOperation: false,
        retainedPreparation: false,
        packageReady: true,
      })?.code,
    ).toBe("UPDATE_HELPER_GO_CORE_REQUIRED");
  });
});

describe("restart confirmation", () => {
  const input = {
    confirmation: { kind: "interrupt-browser", version: "1.2.4" },
    quitApply: false,
    updateVersion: "1.2.4",
    retainedVersion: "1.2.4" as string | null,
  };
  it("is current for the browser interrupt of this very update", () => {
    expect(confirmationStale(input)).toBe(false);
  });
  it.each([
    ["a quit apply", { quitApply: true }],
    [
      "another kind",
      { confirmation: { kind: "something-else", version: "1.2.4" } },
    ],
    [
      "another confirmed version",
      { confirmation: { kind: "interrupt-browser", version: "1.2.5" } },
    ],
    ["another update version", { updateVersion: "1.2.5" }],
    ["an unreadable retained manifest", { retainedVersion: null }],
    ["another retained version", { retainedVersion: "1.2.5" }],
  ])("is stale with %s", (_name, change) => {
    expect(confirmationStale({ ...input, ...change })).toBe(true);
  });
});

describe("quit deadline arithmetic", () => {
  it("expires at the deadline, not before", () => {
    expect(quitDeadlineExpired(999, 1000)).toBe(false);
    expect(quitDeadlineExpired(1000, 1000)).toBe(true);
    expect(quitDeadlineExpired(1001, 1000)).toBe(true);
  });
  it("treats a clock that is not finite as expired", () => {
    expect(quitDeadlineExpired(Number.NaN, 1000)).toBe(true);
    expect(quitDeadlineExpired(Number.POSITIVE_INFINITY, 1000)).toBe(true);
    expect(quitDeadlineExpired(Number.NEGATIVE_INFINITY, 1000)).toBe(true);
  });
  it("floors a timer at one millisecond and caps it at the timer limit", () => {
    expect(quitTimerDelayMs(1000, 1500)).toBe(500);
    expect(quitTimerDelayMs(1000, 1001)).toBe(1);
    expect(quitTimerDelayMs(1000, 1000)).toBe(1);
    expect(quitTimerDelayMs(1000, 500)).toBe(1);
    expect(quitTimerDelayMs(0, 2_147_483_647)).toBe(2_147_483_647);
    expect(quitTimerDelayMs(0, 2_147_483_648)).toBe(2_147_483_647);
    expect(quitTimerDelayMs(0, 1e15)).toBe(2_147_483_647);
  });
});

describe("handoff outcomes", () => {
  it("stays unknown once admission was kept, blocked otherwise", () => {
    expect(quitFailureHandoff(true)).toEqual({
      status: "unknown",
      code: "UPDATE_QUIT_OUTCOME_UNKNOWN",
    });
    expect(quitFailureHandoff(false)).toEqual({
      status: "blocked",
      code: "UPDATE_QUIT_DEADLINE_EXPIRED",
    });
    expect(prepareFailureHandoff(true)).toEqual({
      status: "unknown",
      code: "UPDATE_HANDOFF_UNKNOWN",
    });
    expect(prepareFailureHandoff(false)).toEqual({
      status: "blocked",
      code: "UPDATE_PREPARE_FAILED",
    });
    expect(applyUnsettledCode(true)).toBe("UPDATE_HANDOFF_UNKNOWN");
    expect(applyUnsettledCode(false)).toBe("UPDATE_STAGING_OUTCOME_UNKNOWN");
  });

  it("never reports an unknown outcome as retryable-blocked while kept", () => {
    for (const refusal of [
      quitFailureHandoff(true),
      prepareFailureHandoff(true),
      verificationHandoff("outcome_unknown"),
    ])
      expect(refusal.status).toBe("unknown");
  });
});
