import { describe, expect, it } from "vitest";
import { initial } from "../../../apps/desktop/renderer/snapshot";
import { settings } from "../../../tests/renderer/fixture";
import type { ProductSettings } from "../../pkg/product-settings/contract";
import {
  keySavePatch,
  overtakenStart,
  pendingStarts,
  stoppableStart,
} from "./cancel";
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

describe("a Stop over a pending start", () => {
  it.each([start, repair])("passes the pending %s", (id) => {
    expect(stoppable(snapshot([pending(id)]))).toBe(true);
    // The page's own retained receipt of the same start holds it no more.
    expect(stoppable(snapshot([pending(id)]), [pending(id)])).toBe(true);
  });

  it("leaves every other command refused", () => {
    const value = snapshot([pending(start)]);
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

  it("is sent once", () => {
    expect(stoppable(snapshot([pending(start), pending(stop)]))).toBe(false);
    expect(
      stoppable(
        snapshot([pending(start), { ...pending(stop), state: "unknown" }]),
      ),
    ).toBe(false);
  });

  it.each([start, repair, save])("keeps the unknown %s fencing", (id) => {
    const unknown: Intent = { id, state: "unknown", code: null };
    expect(stoppable(snapshot([unknown]))).toBe(false);
    expect(stoppable(snapshot([pending(start)]), [unknown])).toBe(false);
  });

  it.each([
    "settings:computer.apply-workspace-edit:operation",
    "settings:computer.verify-workspace:workspace",
    "settings:general.update:",
    "settings:connector.configure:",
    "settings:connector.discover-client:",
    "settings:connector.check-health:",
    "update",
  ])("keeps the pending %s fencing", (id) => {
    expect(stoppable(snapshot([pending(id)]))).toBe(false);
    expect(stoppable(snapshot([pending(start), pending(id)]))).toBe(false);
  });

  it("keeps a saved unknown outcome fencing", () => {
    for (const change of [
      (value: ProductSettings) => {
        value.setup.connect.outcomeUnknown = true;
      },
      (value: ProductSettings) => {
        value.setup.hosts.outcomeUnknown = true;
      },
    ])
      expect(stoppable(snapshot([pending(start)], change))).toBe(false);
  });

  it("passes a save-and-connect only once its key is written", () => {
    const intents = [pending(save)];
    // Sent at generation 4; no write of the key is shown yet.
    expect(stoppable(snapshot(intents, undefined, { [save]: 4 }))).toBe(false);
    // The fence is up.
    expect(
      stoppable(
        snapshot(
          intents,
          (value) => {
            value.connectors.secureMcp.generation = 5;
            value.setup.connect.outcomeUnknown = true;
          },
          { [save]: 4 },
        ),
      ),
    ).toBe(false);
    // Written: the connector starts now.
    const written = snapshot(
      intents,
      (value) => {
        value.connectors.secureMcp.generation = 5;
      },
      { [save]: 4 },
    );
    expect(stoppable(written)).toBe(true);
    expect(stoppable(written, [pending(save)])).toBe(true);
    // Of a save this window knows nothing about, nothing is passed.
    expect(stoppable(snapshot(intents))).toBe(false);
  });

  it("passes no released fence before the key of its retry is written", () => {
    // Released, at the generation it was sent over: the write is still to come.
    const released = snapshot([pending(save)], undefined, { [save]: 4 });
    expect(stoppable(released)).toBe(false);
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
    // So does a new key over a fence that main retains nothing of.
    expect(keySavePatch(fenced, retry(null), save)).toEqual({
      keySaves: { [save]: 3 },
    });
    // One that only releases the fence raises it again, as a plain save does.
    const releases = {
      ...fenced,
      credentialRecovery: { generation: 4, revision: 1, tunnelId: null },
    };
    for (const sent of [retry(null), command])
      expect(keySavePatch(releases, sent, save)).toEqual({
        keySaves: { [save]: 4 },
      });
    expect(
      keySavePatch(snapshot(), { kind: "connector.start" }, start),
    ).toBeNull();
  });

  it("names the pending starts, stoppable yet or not", () => {
    const value = snapshot([
      pending(save),
      pending("settings:general.update:"),
    ]);
    expect(pendingStarts(value)).toEqual([save]);
    expect(stoppableStart(value, pending(save))).toBe(false);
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
