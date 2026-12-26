import { describe, expect, it } from "vitest";
import {
  deferredPreferences,
  discoveryFindings,
  preferencesUnreadable,
  releaseChannel,
  skippedPreferences,
  stagingUnknown,
  transportUnknown,
} from "./outcome";
import { UpdatePreferences } from "./record";

const schema = "farol.installed-update-preferences/1" as const;
const buildId = "b".repeat(64);
const candidate = { manifest: { version: "1.2.4", buildId } };

describe("closed outcomes", () => {
  it("fences an unknown staging outcome and an unreadable choice", () => {
    expect(stagingUnknown()).toEqual({
      ok: false,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      recoveryRequired: true,
    });
    expect(preferencesUnreadable()).toEqual({
      ok: false,
      code: "UPDATE_PREFERENCES_UNREADABLE",
      recoveryRequired: true,
    });
    expect(stagingUnknown()).not.toBe(stagingUnknown());
  });
  it("maps the stable update channel to stable and the rest to owner-beta", () => {
    expect(releaseChannel("github-stable")).toBe("stable");
    expect(releaseChannel("github-owner-beta")).toBe("owner-beta");
    expect(releaseChannel("local-preview-only")).toBe("owner-beta");
  });
});

describe("transportUnknown", () => {
  it("is true only for a failure that says it is unknown", () => {
    expect(transportUnknown({ ok: false, certainty: "unknown" })).toBe(true);
    expect(transportUnknown({ ok: false, certainty: "known" })).toBe(false);
    expect(transportUnknown({ ok: false })).toBe(false);
    expect(transportUnknown({ ok: true, certainty: "unknown" })).toBe(false);
  });
});

describe("discoveryFindings", () => {
  const saved = { schema, skipped: null };
  it("tells no candidate from a record that cannot be read", () => {
    expect(discoveryFindings(null, null, saved)).toEqual({
      ok: true,
      release: null,
      declinedBuildId: null,
      choices: { skippedVersion: null, deferredVersion: null },
    });
    expect(discoveryFindings(null, null, null)).toMatchObject({
      ok: true,
      choices: null,
    });
  });
  it("hides and defers nothing itself", () => {
    expect(
      discoveryFindings({ ...candidate, notes: "Fixes" }, buildId, {
        ...saved,
        skipped: { version: "1.2.4", buildId },
        deferredVersion: "1.2.4",
      }),
    ).toEqual({
      ok: true,
      release: { version: "1.2.4", buildId, notes: "Fixes" },
      declinedBuildId: buildId,
      choices: { skippedVersion: "1.2.4", deferredVersion: "1.2.4" },
    });
  });
});

describe("Skip and Later records", () => {
  it("builds a skip that clears the deferral and parses under the schema", () => {
    const record = skippedPreferences("1.2.4", buildId);
    expect(record).toEqual({
      schema,
      skipped: { version: "1.2.4", buildId },
      deferredVersion: null,
    });
    expect(UpdatePreferences.safeParse(record).success).toBe(true);
  });
  it("builds a deferral that keeps the skip", () => {
    const prefs = {
      schema,
      skipped: { version: "1.2.3", buildId },
      deferredVersion: null,
    };
    expect(deferredPreferences(prefs, "1.2.4")).toEqual({
      ...prefs,
      deferredVersion: "1.2.4",
    });
  });
});
