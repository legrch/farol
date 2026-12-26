import { describe, expect, it } from "vitest";
import {
  GITHUB_RELEASE_PAGES,
  GITHUB_RELEASES_API,
  PINNED_TEAM,
  trustsTeam,
} from "./github";

describe("release catalogue pages", () => {
  it("names the API URL and then each later page once", () => {
    expect(GITHUB_RELEASE_PAGES).toEqual([
      GITHUB_RELEASES_API,
      ...[2, 3, 4, 5, 6, 7, 8, 9, 10].map(
        (page) => `${GITHUB_RELEASES_API}&page=${page}`,
      ),
    ]);
  });
});

describe("the publisher of this build", () => {
  it("trusts nobody without a pinned team, and then only that one", () => {
    expect(PINNED_TEAM).toBe("");
    for (const team of ["", undefined, null, "TESTTEAM00"])
      expect(trustsTeam(team, PINNED_TEAM)).toBe(false);
    expect(trustsTeam("TESTTEAM00", "TESTTEAM00")).toBe(true);
    expect(trustsTeam("OTHERTEAM0", "TESTTEAM00")).toBe(false);
    expect(trustsTeam("testteam00", "testteam00")).toBe(false);
  });
});
