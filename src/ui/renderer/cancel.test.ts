import { describe, expect, it } from "vitest";
import { initial } from "../../../apps/desktop/renderer/snapshot";
import { settings } from "../../../tests/renderer/fixture";
import type { ProductSettings } from "../../pkg/product-settings/contract";
import { keySavePatch, overtakenStart, pendingStarts } from "./cancel";
import { commandAllowed } from "./command-eligibility";
import type { Intent, WindowSnapshot } from "./contract";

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
  keySaves?: Record<string, number>,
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
    configuration: { status: "ready", settings: value },
    intents: Object.fromEntries(intents.map((item) => [item.id, item])),
    ...(keySaves ? { keySaves } : {}),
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
    "update",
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
      "connector.configure",
      "connector.check-health",
      "computer.verify-workspace",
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

  it("says what a save had to pass when it was sent", () => {
    const command = {
      kind: "connector.save-and-connect" as const,
      operationId: "465a9d2b-2080-4324-8d68-190efb462e01",
      buildId: "3".repeat(64),
      tunnelId: "tunnel_fixture",
      runtimeKey: "synthetic-private-key",
    };
    expect(keySavePatch(snapshot(), command, save)).toEqual({
      keySaves: { [save]: 4 },
    });
    const fenced = snapshot([], (value) => {
      value.setup.connect.outcomeUnknown = true;
    });
    const retry = (tunnelId: string | null) => ({
      ...command,
      recovery: { generation: 4, revision: 1, tunnelId },
    });
    // A retry that completes the saved key writes under the raised generation.
    expect(keySavePatch(fenced, retry("tunnel_fixture"), save)).toEqual({
      keySaves: { [save]: 3 },
    });
    // One that only releases the fence raises it again, as a plain save does.
    for (const sent of [retry(null), command])
      expect(keySavePatch(fenced, sent, save)).toEqual({
        keySaves: { [save]: 4 },
      });
    expect(
      keySavePatch(snapshot(), { kind: "connector.start" }, start),
    ).toBeNull();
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
    const unknown: Intent = { id: start, state: "unknown", code: null };
    expect(await overtakenStart(unknown, done)).toBe(unknown);
  });
});
