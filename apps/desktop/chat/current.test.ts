import { describe, expect, it } from "vitest";
import { done, preparedBridge, stands } from "../../../tests/support/prepared";
import { createCleanups } from "../host/cleanups";
import { readonlyAccountCurrent, type ReadonlyAccountPorts } from "./current";
import { taskFacts } from "./facts";
import { createOperationLedger } from "./ledger";
import { createPreparedTasks } from "./prepared";

// The pending read-only task's currency check: it holds only while the same
// pending task, route and core are current and Go says the held task may still
// be asked about. What Go compares is in modules/chat/domain/task.

const pending = { operationId: "operation-1" } as never;
const route = {} as never;
const core = {} as never;
const snapshot = { status: "x" } as never;

function check(
  overrides: Partial<ReadonlyAccountPorts> = {},
  go = preparedBridge(),
) {
  return readonlyAccountCurrent({
    configuration: () => ({ snapshot: () => snapshot }),
    pendingTask: () => pending,
    chatGptRoute: () => route,
    desktopGoCore: () => core,
    preparedTasks: createPreparedTasks(
      () => go,
      createOperationLedger(() => null),
      createCleanups(),
    ),
    buildId: "build-1",
    ...overrides,
  })(pending, route, core);
}

describe("readonlyAccountCurrent", () => {
  it("asks Go about the held task with the facts of now", async () => {
    const go = preparedBridge();
    await expect(check({}, go)).resolves.toBe(true);
    expect(go.current).toHaveBeenCalledExactlyOnceWith({
      kind: "readonly",
      operationId: "operation-1",
      facts: taskFacts(snapshot, "build-1"),
    });
  });

  it.each([
    ["another pending task", { pendingTask: () => ({}) as never }],
    ["another route", { chatGptRoute: () => ({}) as never }],
    ["another core", { desktopGoCore: () => ({}) as never }],
  ])("fails for %s, with Go not asked", async (_name, overrides) => {
    const go = preparedBridge();
    await expect(check(overrides, go)).resolves.toBe(false);
    expect(go.current).not.toHaveBeenCalled();
  });

  it.each([
    ["Go says no", done({ ...stands, confirmable: false })],
    ["Go refused", { status: "refused", code: "X" } as const],
    ["the answer was lost", { status: "unknown", code: "X" } as const],
  ])("fails when %s", async (_name, answer) => {
    const go = preparedBridge({ current: async () => answer });
    await expect(check({}, go)).resolves.toBe(false);
  });

  // Go judged the facts it was given: a yes about other settings is no yes.
  it("fails when the settings changed while Go was asked", async () => {
    let held: unknown = snapshot;
    const go = preparedBridge({
      current: async () => {
        held = {
          status: "ready",
          settings: {
            setup: { chatgpt: { outcomeUnknown: true }, computer: {} },
            computer: { generation: 2, workspaces: [] },
          },
        };
        return done(stands);
      },
    });
    await expect(
      check({ configuration: () => ({ snapshot: () => held as never }) }, go),
    ).resolves.toBe(false);
  });

  it("fails when the preview was replaced while Go was asked", async () => {
    let held: unknown = pending;
    const go = preparedBridge({
      current: async () => {
        held = {};
        return done(stands);
      },
    });
    await expect(check({ pendingTask: () => held as never }, go)).resolves.toBe(
      false,
    );
  });
});
