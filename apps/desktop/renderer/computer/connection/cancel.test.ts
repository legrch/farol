import { published } from "../../../../../tests/fixtures/steps";
import { describe, expect, it } from "vitest";
import { initial } from "../../window/snapshot";
import { settings } from "../../../../../tests/renderer/fixture";
import type { ProductSettings } from "../../../ipc/configuration/contract";
import { overtakenStart, pendingStarts, STOPPED_BY_OWNER } from "./cancel";
import { commandAllowed } from "../../command/admission/allowed";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

const start = "settings:connector.start:";
const repair = "settings:connector.repair:";
const save =
  "settings:connector.save-and-connect:465a9d2b-2080-4324-8d68-190efb462e01";
const stop = "settings:connector.stop:";
const pending = (id: string): Intent => ({
  id,
  state: "pending",
  code: null,
  inFlight: true,
});

function snapshot(
  intents: Intent[] = [],
  change: (value: ProductSettings) => void = () => {},
): WindowSnapshot {
  const value = settings();
  value.connectors.secureMcp.credential = "stored";
  value.connectors.secureMcp.generation = 4;
  change(value);
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    buildId: "3".repeat(64),
    configuration: published(value),
    intents: Object.fromEntries(intents.map((item) => [item.id, item])),
  };
}
const stoppable = (value: WindowSnapshot, local: Intent[] = []) =>
  commandAllowed(value, "connector.stop", undefined, local);

describe("the owner's Stop", () => {
  it.each([start, repair, save])(
    "goes over a %s under way or of unknown outcome",
    (id) => {
      const unknown: Intent = { id, state: "unknown", code: null };
      expect(stoppable(snapshot([pending(id)]))).toBe(true);
      expect(stoppable(snapshot([unknown]))).toBe(true);
      expect(stoppable(snapshot([pending(start)]), [unknown])).toBe(true);
    },
  );

  it.each([
    "settings:computer.apply-workspace-edit:operation",
    "settings:general.update:",
    "settings:connector.check-health:",
  ])("goes over the pending %s, which holds other commands", (id) => {
    expect(stoppable(snapshot([pending(id)]))).toBe(true);
    expect(commandAllowed(snapshot([pending(id)]), "connector.start")).toBe(
      false,
    );
  });

  it("goes over every saved unknown outcome, and nothing else does", () => {
    const value = snapshot([], (settings) => {
      settings.setup.connect.outcomeUnknown = true;
      settings.setup.hosts.outcomeUnknown = true;
    });
    expect(stoppable(value)).toBe(true);
    for (const kind of [
      "connector.start",
      "connector.repair",
      "connector.save-and-connect",
      "connector.check-health",
      "computer.guide-folder",
      "general.update",
    ] as const)
      expect(commandAllowed(value, kind), kind).toBe(false);
  });

  it("is sent once while it is under way, and again after it went unconfirmed", () => {
    expect(stoppable(snapshot([pending(stop)]))).toBe(false);
    expect(stoppable(snapshot(), [pending(stop)])).toBe(false);
    expect(stoppable(snapshot([{ ...pending(stop), state: "unknown" }]))).toBe(
      true,
    );
  });

  it("names the pending starts", () => {
    const value = snapshot([
      pending(save),
      pending("settings:general.update:"),
    ]);
    expect(pendingStarts(value)).toEqual([save]);
    expect(pendingStarts(snapshot(), [pending(repair)])).toEqual([repair]);
  });

  it("marks a start cancelled only over a confirmed Stop and a known end", async () => {
    const refused: Intent = {
      id: start,
      state: "refused",
      code: "CONNECTOR_START_FAILED",
    };
    const done = Promise.resolve<Intent>({
      id: stop,
      state: "applied",
      code: null,
    });
    expect(await overtakenStart(refused, done)).toEqual({
      ...refused,
      cancelled: true,
    });
    expect(await overtakenStart(refused, undefined)).toBe(refused);
    for (const state of ["refused", "unknown"] as const)
      expect(
        await overtakenStart(
          refused,
          Promise.resolve({ id: stop, state, code: null }),
        ),
      ).toBe(refused);
    // Go's word that the owner disconnected ends only the folder flow's start.
    const disconnected = { ...refused, code: STOPPED_BY_OWNER };
    expect(await overtakenStart(disconnected, undefined, true)).toEqual({
      ...disconnected,
      cancelled: true,
    });
    expect(await overtakenStart(disconnected, undefined)).toBe(disconnected);
    expect(await overtakenStart(refused, undefined, true)).toBe(refused);
    const stopped = { ...disconnected, id: stop };
    expect(await overtakenStart(stopped, undefined, true)).toBe(stopped);
    const unknown: Intent = { id: start, state: "unknown", code: null };
    expect(await overtakenStart(unknown, done)).toBe(unknown);
  });
});
