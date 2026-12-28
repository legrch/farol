import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import { UnresolvedActionsContent } from "../../apps/desktop/renderer/unresolved";
import {
  commandAllowed,
  dependencyFences,
  earlierClientSentence,
} from "../../src/ui/renderer/command-eligibility";
import type { Intent, WindowSnapshot } from "../../src/ui/renderer/contract";
import { setupStepCheck } from "../../apps/desktop/renderer/pages/setup/gate";
import { initial } from "../../apps/desktop/renderer/snapshot";
import { buildId, readySettings } from "./setup-fixture";

// What the window does with a Stop or a start that only waited for an earlier
// connection's client. Go alone says what became of that client.
const code = "CONNECTOR_EARLIER_CLIENT_ENDING";
type Phase = "closing" | "open" | "closed";

function snapshot(
  id: string,
  phase?: Phase,
  given: Readonly<{ code?: string; saved?: boolean }> = {},
): WindowSnapshot {
  const settings = readySettings();
  settings.setup.connect.outcomeUnknown = given.saved ?? false;
  const intent: Intent = { id, state: "unknown", code: given.code ?? code };
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    connectionRuntime: "running",
    buildId,
    configuration: {
      status: "ready",
      settings,
      ...(phase ? { earlierClient: phase } : {}),
    },
    intents: { [id]: intent },
  };
}

const stop = "settings:connector.stop:";
const start = "settings:connector.start:";

describe.each([stop, start])("a result of %s over an earlier client", (id) => {
  const kind = id === stop ? "connector.stop" : "connector.start";
  // The owner's Stop may be pressed again while its own result is unknown.
  const again = id === stop;

  it("fences until Go says the client closed", () => {
    for (const phase of [undefined, "closing", "open"] as const) {
      const held = snapshot(id, phase);
      expect(commandAllowed(held, kind), phase).toBe(again);
      expect(dependencyFences(held, "computer").unknown, phase).toBe(true);
    }
    const closed = snapshot(id, "closed");
    expect(commandAllowed(closed, kind)).toBe(true);
    expect(dependencyFences(closed, "computer").unknown).toBe(false);
  });

  it("keeps fencing for another code or a saved unknown outcome", () => {
    for (const held of [
      snapshot(id, "closed", { code: "CONNECTOR_STOP_UNCONFIRMED" }),
      snapshot(id, "closed", { saved: true }),
    ]) {
      expect(commandAllowed(held, kind)).toBe(again);
      expect(dependencyFences(held, "computer").unknown).toBe(true);
    }
  });
});

describe("the sentence over an earlier client", () => {
  const said = (phase: Phase | undefined, ofStop: boolean, given = code) =>
    earlierClientSentence(given, ofStop, snapshot(stop, phase));

  it("asks nothing of the owner while Go is asking", () => {
    expect(said("closing", true)).toBe(
      "The previous connection is still closing. Farol checks again by itself.",
    );
    expect(said("closing", false)).toBe(
      "The previous connection is still closing. You may start again when it has closed.",
    );
  });

  it("says what is known after the last question and once it closed", () => {
    for (const ofStop of [true, false])
      expect(said("open", ofStop)).toBe(
        "The previous connection has not closed, and Farol has stopped checking. Restarting your Mac ends it.",
      );
    expect(said("closed", true)).toBe("The previous connection has closed.");
    expect(said("closed", false)).toBe(
      "The previous connection has closed. You may start again.",
    );
  });

  it("is silent for another code and where Go says nothing", () => {
    expect(said(undefined, true)).toBeNull();
    expect(said("closing", true, "CONNECTOR_STOP_UNCONFIRMED")).toBeNull();
  });
});

describe("the ChatGPT app step over an earlier client", () => {
  it.each(["closing", "open"] as const)("says it while %s", (phase) => {
    expect(setupStepCheck(snapshot(stop, phase), "attachment").cause).toBe(
      earlierClientSentence(code, true, snapshot(stop, phase)),
    );
  });
});

// Once it closed, only the connection step still says so, of its own results,
// and only while this Mac is not connected again.
describe("an earlier client that has closed", () => {
  const connected = () => snapshot(stop, "closed");
  const stopped = (id: string) => {
    const seen = snapshot(id, "closed");
    if (seen.configuration?.status === "ready")
      seen.configuration.settings.connectors.secureMcp!.runtime = null;
    return seen;
  };

  it("says nothing of it once this Mac is connected again", () => {
    for (const step of ["folders", "connection", "attachment"] as const)
      expect(setupStepCheck(connected(), step).waited, step).toBeNull();
  });

  it("says it in the connection step alone until then", () => {
    expect(setupStepCheck(stopped(start), "connection").cause).toBe(
      "The previous connection has closed. You may start again.",
    );
    for (const step of ["folders", "attachment"] as const)
      expect(setupStepCheck(stopped(start), step).waited, step).toBeNull();
  });
});

describe("the unresolved actions view", () => {
  it.each([
    [
      "closing",
      "The previous connection is still closing. Farol checks again by itself.",
    ],
    [
      "open",
      "The previous connection has not closed, and Farol has stopped checking. Restarting your Mac ends it.",
    ],
    ["closed", "No unresolved actions."],
  ] as const)("while %s", async (phase, shown) => {
    Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
    const host = document.createElement("div");
    const root = createRoot(host);
    await act(async () =>
      root.render(
        createElement(UnresolvedActionsContent, {
          snapshot: snapshot(stop, phase),
          facade: {} as never,
          actions: { allowed: () => false } as never,
          settings: readySettings(),
        } as never),
      ),
    );
    expect(host.textContent).toContain(shown);
    expect(host.querySelectorAll("li")).toHaveLength(
      phase === "closed" ? 0 : 1,
    );
    await act(async () => root.unmount());
  });
});
