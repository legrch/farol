import { describe, expect, it, vi } from "vitest";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import {
  followsSelectedTask,
  sendTask,
  taskFailure,
  taskReceiptUnknown,
  type TaskPorts,
} from "./send";

const intent = (state: Intent["state"], code: string | null): Intent => ({
  id: "k",
  state,
  code,
});

describe("outcome classification", () => {
  it("a malformed task receipt is unknown, never refused", () => {
    expect(taskReceiptUnknown("k").state).toBe("unknown");
  });
  it("only explicit unknown task failures stay unknown", () => {
    expect(taskFailure("TASK_OUTCOME_UNKNOWN", "k").state).toBe("unknown");
    expect(taskFailure("X_OUTCOME_UNKNOWN_Y", "k").state).toBe("unknown");
    expect(taskFailure("TASK_CANCEL_FAILED", "k").state).toBe("unknown");
    expect(taskFailure("TASK_REFUSED", "k")).toEqual(
      intent("refused", "TASK_REFUSED"),
    );
  });
});

const readyState = (patch: Partial<WindowSnapshot> = {}): WindowSnapshot => ({
  ...initial,
  status: "current",
  runtime: "ready",
  ...patch,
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
