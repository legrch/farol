import { expect, it } from "vitest";
import { freshReviewAppData } from "./review";

it("refuses a review marker without a version-four identifier", () => {
  expect(() =>
    freshReviewAppData("/data", "review:12345678-1234-1321-8123-123456789abc"),
  ).toThrow("DESKTOP_REVIEW_PROFILE_INVALID");
});
