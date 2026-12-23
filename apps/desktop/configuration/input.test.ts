import { describe, expect, it } from "vitest";

import * as input from "./input";
import * as productConfiguration from "./product";

describe("configuration input re-exports", () => {
  it("serves the same values from product-configuration", () => {
    expect(productConfiguration.WORKSPACE_DRIFT_NEEDS_ACTION).toBe(
      input.WORKSPACE_DRIFT_NEEDS_ACTION,
    );
  });
});

describe("folder drift", () => {
  it("names the drift action", () => {
    expect(input.WORKSPACE_DRIFT_NEEDS_ACTION).toContain("Check each folder");
  });
});
