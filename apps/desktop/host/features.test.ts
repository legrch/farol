import { describe, expect, it } from "vitest";

import { FAROL_MODEL_ENABLED } from "./features";

describe("unqualified production routes", () => {
  it("keeps unqualified production routes disabled", () => {
    expect(FAROL_MODEL_ENABLED).toBe(false);
  });
});
