import { describe, expect, it } from "vitest";
import { GITHUB_RELEASE_PAGES, GITHUB_RELEASES_API } from "./github";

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
