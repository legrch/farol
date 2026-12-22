import { expect, it } from "vitest";
import {
  parseInstallOnQuitPreference,
  unresolvedStageCodes,
  updateOutcomeUnresolved,
} from "./installed";

const confirmed = {
  status: "confirmed",
  scope: "install-on-normal-quit",
  enabled: true,
};

it("takes consent only from the exact install-on-quit record", () => {
  expect(parseInstallOnQuitPreference(confirmed)).toEqual(confirmed);
  for (const value of [
    { status: "confirmed", enabled: true },
    { ...confirmed, scope: "download-and-install" },
    { ...confirmed, extra: true },
    true,
    null,
    { status: "unknown", enabled: true, code: "LOST" },
    { status: "unknown", enabled: false, code: "not a code" },
  ])
    expect(parseInstallOnQuitPreference(value)).toBeNull();
  const blocked = { status: "blocked", enabled: false, code: "NOT_READY" };
  expect(parseInstallOnQuitPreference(blocked)).toEqual(blocked);
});

it("keeps unknown and unconfirmed stage codes unresolved", () => {
  for (const code of ["UPDATE_UNKNOWN", ...unresolvedStageCodes])
    expect(updateOutcomeUnresolved(code)).toBe(true);
  for (const code of ["UPDATE_NETWORK_FAILURE", null, undefined])
    expect(updateOutcomeUnresolved(code)).toBe(false);
});
