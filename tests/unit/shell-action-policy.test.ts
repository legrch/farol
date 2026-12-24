import { describe, expect, it } from "vitest";
import { ProductConfigurationCommandSchema } from "../../src/pkg/product-settings/contract";
import {
  AGENT_AUTHORITY_CHANGED,
  agentAuthorityUnchanged,
} from "../../src/ui/shell-action-policy";

describe("the commands a shell action relies on", () => {
  it("uses a separate command for a completed background app check", () => {
    expect(
      ProductConfigurationCommandSchema.safeParse({
        kind: "chatgpt.verification-return",
      }).success,
    ).toBe(true);
  });
});

describe("whether a surviving assignment may still be run", () => {
  const grant = {
    workspaceId: "workspace-1",
    configGeneration: 4,
    hostExecutablePath: "/opt/codex",
  };

  it("runs when the grant it was written under has not moved", () => {
    expect(agentAuthorityUnchanged(grant, { ...grant })).toBe(true);
  });

  it("refuses when the workspace, the generation or the host changed", () => {
    expect(
      agentAuthorityUnchanged(grant, { ...grant, workspaceId: "workspace-2" }),
    ).toBe(false);
    expect(
      agentAuthorityUnchanged(grant, { ...grant, configGeneration: 5 }),
    ).toBe(false);
    expect(
      agentAuthorityUnchanged(grant, { ...grant, hostExecutablePath: null }),
    ).toBe(false);
  });

  it("refuses when either side has no grant at all", () => {
    // Revocation reads as an absent grant; preserving text is not
    // permission to execute stale input.
    expect(agentAuthorityUnchanged(grant, null)).toBe(false);
    expect(agentAuthorityUnchanged(null, grant)).toBe(false);
    expect(agentAuthorityUnchanged(null, null)).toBe(false);
  });

  it("has a sentence that says what changed and what to do", () => {
    expect(AGENT_AUTHORITY_CHANGED).toContain("workspace or host changed");
    expect(AGENT_AUTHORITY_CHANGED).toContain("run it again");
  });
});
