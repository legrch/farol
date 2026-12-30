import { describe, expect, it } from "vitest";
import { MAX_PREPARED_COMPOSER_CHARACTERS } from "../scripts";
import {
  activatedControlSchema,
  activatedTaskSchema,
  activityProbeSchema,
  appBindingSchema,
  preparedTaskSchema,
  probeSchema,
} from "./probe";

const accepts =
  (schema: { safeParse(value: unknown): { success: boolean } }) =>
  (value: unknown) =>
    schema.safeParse(value).success;

describe("the readiness probe", () => {
  const ok = accepts(probeSchema);

  it("takes exactly the two flags", () => {
    expect(ok({ composerVisible: true, signInVisible: false })).toBe(true);
    expect(ok({ composerVisible: true })).toBe(false);
    expect(ok({ composerVisible: 1, signInVisible: false })).toBe(false);
    expect(
      ok({ composerVisible: true, signInVisible: false, extra: true }),
    ).toBe(false);
  });
});

describe("the prepared task reply", () => {
  const parse = (value: unknown) => preparedTaskSchema.safeParse(value);
  const prepared = {
    ready: true,
    baselineAssistantCount: 0,
    baselineUserCount: 1,
  };

  it("accepts each in-page refusal as its own closed shape", () => {
    for (const refusal of [
      { navigated: true },
      { appSelectionLost: true },
      { draftPresent: true },
    ]) {
      expect(parse(refusal).success).toBe(true);
    }
    expect(parse({ navigated: false }).success).toBe(false);
    expect(parse({ navigated: true, ready: true }).success).toBe(false);
  });

  it("defaults the baseline message ids to none", () => {
    const parsed = parse(prepared);
    expect(parsed.success && parsed.data).toEqual({
      ...prepared,
      baselineMessageIds: [],
    });
  });

  it("keeps the prepared composer text within the prompt limit", () => {
    const text = (length: number) => ({
      ...prepared,
      preparedComposerText: "x".repeat(length),
    });
    expect(parse(text(MAX_PREPARED_COMPOSER_CHARACTERS)).success).toBe(true);
    expect(parse(text(MAX_PREPARED_COMPOSER_CHARACTERS + 1)).success).toBe(
      false,
    );
  });

  it("bounds the baseline counts and ids", () => {
    expect(parse({ ...prepared, baselineUserCount: -1 }).success).toBe(false);
    expect(parse({ ...prepared, baselineAssistantCount: 1.5 }).success).toBe(
      false,
    );
    expect(
      parse({ ...prepared, baselineMessageIds: ["a".repeat(256)] }).success,
    ).toBe(true);
    expect(
      parse({ ...prepared, baselineMessageIds: ["a".repeat(257)] }).success,
    ).toBe(false);
    expect(parse({ ...prepared, baselineMessageIds: [""] }).success).toBe(
      false,
    );
    expect(
      parse({
        ...prepared,
        baselineMessageIds: Array.from({ length: 512 }, (_, i) => `m${i}`),
      }).success,
    ).toBe(true);
    expect(
      parse({
        ...prepared,
        baselineMessageIds: Array.from({ length: 513 }, (_, i) => `m${i}`),
      }).success,
    ).toBe(false);
  });
});

describe("the send acknowledgement", () => {
  it("is a control click, or one of the in-page refusals", () => {
    const ok = accepts(activatedTaskSchema);
    expect(ok({ activated: true })).toBe(true);
    expect(ok({ activated: false })).toBe(true);
    expect(ok({ navigated: true })).toBe(true);
    expect(ok({ appSelectionLost: true })).toBe(true);
    expect(ok({ draftPresent: true })).toBe(true);
    expect(ok({ activated: true, navigated: true })).toBe(false);
    expect(ok({})).toBe(false);
  });

  it("takes the stop control's acknowledgement as exactly one flag", () => {
    const ok = accepts(activatedControlSchema);
    expect(ok({ activated: true })).toBe(true);
    expect(ok({ navigated: true })).toBe(false);
    expect(ok({ activated: true, extra: 1 })).toBe(false);
  });
});

describe("the activity probe", () => {
  it("is exactly the running flag", () => {
    const ok = accepts(activityProbeSchema);
    expect(ok({ running: false })).toBe(true);
    expect(ok({ running: "yes" })).toBe(false);
    expect(ok({ running: true, extra: 1 })).toBe(false);
  });
});

describe("the app binding reply", () => {
  const ok = accepts(appBindingSchema);

  it("is bound, navigated, or blocked for a known reason", () => {
    expect(ok({ state: "bound" })).toBe(true);
    expect(ok({ state: "navigated" })).toBe(true);
    for (const reason of [
      "missing",
      "ambiguous",
      "conflict",
      "draft_present",
      "selection_not_observed",
    ])
      expect(ok({ state: "blocked", reason })).toBe(true);
  });

  it("refuses an unknown state, an unknown reason and a stray reason", () => {
    expect(ok({ state: "unbound" })).toBe(false);
    expect(ok({ state: "blocked" })).toBe(false);
    expect(ok({ state: "blocked", reason: "lost" })).toBe(false);
    expect(ok({ state: "bound", reason: "missing" })).toBe(false);
  });
});
