import { expect, it, vi } from "vitest";
import {
  stepWindow,
  workspaceId,
  selectionId,
} from "../../../../tests/renderer/setup-fixture";
import { foldersStep } from "../computer/folder/step";
import { settledEdit } from "../command/dispatch/intents";
import { FLOW_STOP_INTENT } from "../command/feedback/stop";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import { initial } from "./snapshot";
import { createStore } from "./store";
import { createWrites } from "./writes";

const id = "settings:computer.rename:";
function owner(settled: boolean) {
  const store = createStore(
    {
      ...initial,
      status: "current",
      configuration: { status: "ready" } as WindowSnapshot["configuration"],
      intents: {
        [id]: {
          id,
          state: "unknown",
          code: "CONFIGURATION_OUTCOME_UNKNOWN",
        },
      },
    },
    { consequences: [], published: () => {} },
  );
  const release = vi.fn();
  const read = vi.fn(async () => ({ status: "adopted", settled }) as never);
  return {
    store,
    release,
    read,
    writes: createWrites({ ...store, release, read, observe: vi.fn() }),
  };
}

it("releases an unconfirmed write after a settled settings read", async () => {
  const { store, release, writes } = owner(true);
  await writes.refresh();
  expect(release.mock.calls).toEqual([[id]]);
  expect(store.snapshot().intents[id]).toMatchObject({
    state: "unknown",
    savedValueRead: true,
  });
});

it("answers no write from a read that others were still under way of", async () => {
  const { store, release, writes } = owner(false);
  await writes.refresh();
  expect(release).not.toHaveBeenCalled();
  expect(store.snapshot().intents[id]?.savedValueRead).toBeUndefined();
});

const guideId = `settings:computer.guide-folder:${workspaceId}`;
const lost: Intent = {
  id: guideId,
  state: "unknown",
  code: "CONFIGURATION_OUTCOME_UNKNOWN",
  guideOperationId: selectionId,
  guideCheckOnly: true,
};

function lostGuide(settled: boolean, stop = false) {
  const snapshot = stepWindow({
    intents: { [guideId]: lost },
    setupCheckOrder: { [guideId]: 7 },
  });
  const store = createStore(snapshot, {
    consequences: [],
    published: () => {},
  });
  const observe = vi.fn(async () => ({
    ok: false,
    error: stop ? "CONNECTOR_STOP_UNCONFIRMED" : "WORKSPACE_ROOT_CHANGED",
    snapshot: snapshot.configuration,
    guide: {
      operationId: selectionId,
      workspaceId,
      state: stop ? "unknown" : "failed",
      step: stop ? "stop" : "verify",
      leftStopped: false,
      reconnected: false,
    },
  }));
  const release = vi.fn();
  const read = vi.fn(async () => ({ status: "adopted", settled }) as never);
  return {
    store,
    release,
    observe,
    read,
    writes: createWrites({ ...store, release, read, observe }),
  };
}

it("shows an observed refusal over passing saved evidence at the original order", async () => {
  const { store, writes, observe, read, release } = lostGuide(true);
  expect(foldersStep(stepWindow()).allowed).toBe(true);
  await writes.refresh();
  expect(observe.mock.calls).toEqual([
    [
      {
        kind: "computer.guide-folder",
        operationId: selectionId,
        workspaceId,
        observe: true,
      },
    ],
  ]);
  expect(read).toHaveBeenCalledWith(true);
  expect(release).toHaveBeenCalledWith(guideId);
  const current = store.snapshot();
  expect(current.intents[guideId]).toMatchObject({
    ...lost,
    savedValueRead: true,
    guide: { operationId: selectionId, step: "verify" },
  });
  expect(current.setupCheckOrder).toEqual({ [guideId]: 7 });
  const result = settledEdit(lost, current);
  expect(result).toMatchObject({
    id: guideId,
    state: "refused",
    code: "WORKSPACE_ROOT_CHANGED",
  });
  const gate = foldersStep(current, false, [result!]);
  expect(gate.allowed).toBe(false);
  expect(gate.cause).toContain("folder or its saved settings changed");
  expect(gate.failures).toContain(`${guideId}#7`);
  await writes.refresh();
  expect(observe).toHaveBeenCalledTimes(1);
});

it("keeps an observation fenced until the saved read settles", async () => {
  const { store, writes, release } = lostGuide(false);
  await writes.refresh();
  expect(release).not.toHaveBeenCalled();
  expect(foldersStep(store.snapshot()).state).toBe("unknown");
  expect(settledEdit(lost, store.snapshot())).toBeNull();
});

it("keeps a lost guide Stop behind the Disconnect fence", async () => {
  const { store, writes, release } = lostGuide(true, true);
  await writes.refresh();
  expect(release).not.toHaveBeenCalled();
  expect(store.snapshot().intents[FLOW_STOP_INTENT]?.guide?.step).toBe("stop");
  expect(foldersStep(store.snapshot()).state).toBe("unknown");
});
