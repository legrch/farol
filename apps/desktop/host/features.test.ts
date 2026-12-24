import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

import {
  FAROL_BACKED_PRODUCT_AGENT_ENABLED,
  FAROL_MODEL_ENABLED,
  farolBackedProductAgentRoute,
} from "./features";

describe("unqualified production routes", () => {
  it("keeps unqualified production routes disabled", () => {
    expect(FAROL_MODEL_ENABLED).toBe(false);
    expect(FAROL_BACKED_PRODUCT_AGENT_ENABLED).toBe(false);
    expect(farolBackedProductAgentRoute()).toBeNull();
  });

  it("selects the explicit Farol provider-local route if separately qualified", () => {
    expect(farolBackedProductAgentRoute(true)).toEqual({
      model: "chatgpt",
      effort: "low",
    });
  });
});

// A Route B turn with host tools tells ChatGPT to call a connector tool by name
// (runtime/route.ts). The model route must not open while the connector
// (bridge/mcp.ts) serves no tool of that name.
describe("host tools of the model route", () => {
  const source = (file: string) =>
    readFileSync(new URL(file, import.meta.url), "utf8");

  it("stays off until the connector serves the tool the prompt names", () => {
    const named = /connector tool (farol_[a-z_]+)/u.exec(
      source("../runtime/route.ts"),
    )?.[1];
    expect(named).toBeDefined();
    const served = new RegExp(`registerTool\\(\\s*"${named}"`, "u").test(
      source("../bridge/mcp.ts"),
    );
    expect(FAROL_MODEL_ENABLED && !served).toBe(false);
  });
});
