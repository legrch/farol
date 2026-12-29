import { describe, expect, it, vi } from "vitest";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { followsSelectedTask, sendTask, type TaskPorts } from "./send";

const intent = (state: Intent["state"], code: string | null): Intent => ({
  id: "k",
  state,
  code,
});

const readyState = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  status: "current",
  runtime: "ready",
  ...patch,
});

describe("task receipts", () => {
  const state = { revision: 1, tasks: [] };
  const failed = { ok: false, error: "TASK_CANCEL_FAILED", state };
  it.each([
    [failed, intent("unknown", "TASK_CANCEL_FAILED")],
    [{ ...failed, effect: "refused" }, intent("refused", "TASK_CANCEL_FAILED")],
    [
      { ...failed, error: "TASK_OUTCOME_UNKNOWN" },
      intent("unknown", "TASK_OUTCOME_UNKNOWN"),
    ],
    [
      { ...failed, error: "TASK_NOT_RUNNING" },
      intent("refused", "TASK_NOT_RUNNING"),
    ],
    [{ ok: true, selectedTaskId: null, state }, intent("applied", null)],
  ] as const)(
    "adopts the state and preserves the effect of %o",
    async (answer, expected) => {
      const h = await cancel(answer);
      expect(h.result).toEqual(expected);
      expect(h.adoptTasks).toHaveBeenCalledWith(state);
    },
  );

  it.each([
    null,
    { ...failed, effect: "applied" },
    { ...failed, error: "TASK_OUTCOME_UNKNOWN", effect: "refused" },
    { ...failed, error: "X_OUTCOME_UNKNOWN_Y" },
  ])("holds a missing or malformed result %o as unknown", async (answer) => {
    const h = await cancel(answer);
    expect(h.result).toEqual(intent("unknown", "TASK_OUTCOME_UNKNOWN"));
    expect(h.adoptTasks).not.toHaveBeenCalled();
  });

  async function cancel(answer: unknown) {
    const task = vi.fn(async () => answer);
    const adoptTasks = vi.fn();
    const result = await sendTask(
      {
        api: { task },
        snapshot: () => readyState(),
        disposed: () => false,
        dispatch: (_key, _payload, run) => run(),
        adoptTasks,
        staleRevision: () => 0,
        navigationRevision: () => 0,
        navigate: vi.fn(),
      },
      { kind: "task.cancel", taskId: "t" },
      "k",
    );
    expect(task).toHaveBeenCalledTimes(1);
    return { result, adoptTasks };
  }
});

describe("followsSelectedTask", () => {
  const selected = { taskId: "t", sessionId: "s", turnId: "u" };
  const state = readyState({
    tasks: { revision: 1, tasks: [selected] },
    overlay: "none",
  } as Partial<WindowSnapshot>);
  const input = {
    sameContext: true,
    state,
    selected: selected as Parameters<typeof followsSelectedTask>[0]["selected"],
    navigationUnchanged: true,
  };
  it("follows only when every fence still holds", () => {
    expect(followsSelectedTask(input)).toBe(true);
    expect(followsSelectedTask({ ...input, sameContext: false })).toBe(false);
    expect(followsSelectedTask({ ...input, navigationUnchanged: false })).toBe(
      false,
    );
    expect(
      followsSelectedTask({
        ...input,
        state: { ...state, overlay: "search" },
      }),
    ).toBe(false);
    expect(
      followsSelectedTask({
        ...input,
        state: { ...state, runtime: "starting" },
      }),
    ).toBe(false);
    expect(
      followsSelectedTask({
        ...input,
        selected: { ...selected, turnId: "other" } as typeof input.selected,
      }),
    ).toBe(false);
  });
});

it("refuses a command that is none, and sends nothing", async () => {
  const dispatch = vi.fn();
  const answer = await sendTask(
    { dispatch } as unknown as TaskPorts,
    {} as never,
    "k",
  );
  expect(answer).toEqual(intent("refused", "TASK_COMMAND_INVALID"));
  expect(dispatch).not.toHaveBeenCalled();
});
