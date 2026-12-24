import { describe, expect, it } from "vitest";
import type { Intent, WindowSnapshot } from "../../src/ui/renderer/contract";
import { setupStepCheck } from "../../src/ui/renderer/setup-gate";
import { initial } from "../../apps/desktop/renderer/snapshot";
import { buildId, readySettings } from "./setup-fixture";

// What the owner reads in the setup step where the connection helper ended or
// never got ready, or the server refuses what it asks.
function snapshot(
  given: Readonly<{ refused?: string; transport?: string }>,
): WindowSnapshot {
  const settings = readySettings();
  if (given.refused) settings.connectors.secureMcp!.runtime = null;
  const intent: Intent | null = given.refused
    ? {
        id: "settings:connector.start:1",
        state: "refused",
        code: given.refused,
      }
    : null;
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    buildId,
    configuration: { status: "ready", settings },
    intents: intent ? { [intent.id]: intent } : {},
    ...(given.transport
      ? {
          connectionStatus: {
            revision: 1,
            validUntilMillis: null,
            state: given.transport,
            marker: "!",
            label: "Connection needs attention",
            attention: true,
            detail: "",
            delivery: "",
          } as NonNullable<WindowSnapshot["connectionStatus"]>,
        }
      : {}),
  };
}

describe("why the connection step did not pass", () => {
  it.each([
    [
      "CONNECTOR_CONFIGURE_FAILED",
      "The connection helper could not write its settings. Try Connect again; if it keeps failing, reinstall Farol.",
    ],
    [
      "CONNECTOR_DOCTOR_FAILED",
      "The connection helper’s own check failed. Confirm the tunnel ID and the key, then connect again.",
    ],
    [
      "CONNECTOR_RUNTIME_UNREACHABLE",
      "The connection helper stopped or did not become ready. Try Connect again; if it keeps failing, restart Farol.",
    ],
  ])("says what %s is", (code, sentence) => {
    expect(
      setupStepCheck(snapshot({ refused: code }), "connection").cause,
    ).toBe(sentence);
  });

  it("does not call a refused connection connected", () => {
    expect(setupStepCheck(snapshot({}), "connection")).toMatchObject({
      state: "success",
      allowed: true,
    });
    expect(
      setupStepCheck(snapshot({ transport: "action_required" }), "connection"),
    ).toMatchObject({
      state: "refused",
      allowed: false,
      cause:
        "OpenAI refuses this connection. Check that the tunnel still exists and that this key may use it.",
      action: { kind: "guide", destination: "tunnels" },
    });
    for (const transport of ["unavailable", "unobserved", "checking"])
      expect(
        setupStepCheck(snapshot({ transport }), "connection").state,
        transport,
      ).toBe("success");
  });
});
