import { expect, it } from "vitest";
import {
  compareReleaseVersions,
  parseReleaseVersion,
  versionBelongsToChannel,
} from "./version";

it.each([
  ["1.0.0", "1.0.0-rc.1", 1],
  ["1.0.0-rc.1", "1.0.0", -1],
  ["1.0.10", "1.0.9", 1],
  ["1.0.0-owner.beta.10", "1.0.0-owner.beta.9", 1],
  ["1.0.0-1", "1.0.0-alpha", -1],
  ["1.0.0-alpha", "1.0.0-alpha.1", -1],
  ["1.0.0-b", "1.0.0-a", 1],
  ["9007199254740993.0.0", "9007199254740992.0.0", 1],
  ["1.2.3", "1.2.3", 0],
  ["1.2", "1.2.3", null],
])("orders %s against %s as %s", (left, right, expected) => {
  expect(compareReleaseVersions(left, right)).toBe(expected);
});

it("refuses non-canonical versions and keeps channels apart", () => {
  for (const value of ["01.0.0", "1.0.0-01", "v1.0.0", 1])
    expect(parseReleaseVersion(value)).toBeNull();
  expect(versionBelongsToChannel("1.0.0", "stable")).toBe(true);
  expect(versionBelongsToChannel("1.0.0-owner.beta.1", "stable")).toBe(false);
  expect(versionBelongsToChannel("1.0.0-owner.beta.1", "owner-beta")).toBe(
    true,
  );
  for (const value of ["1.0.0", "1.0.0-owner.beta.x", "1.0.0-owner.beta.1.2"])
    expect(versionBelongsToChannel(value, "owner-beta")).toBe(false);
});
