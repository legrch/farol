import { describe, expect, it, vi } from "vitest";
import { TaskMutationGate } from "./gate";
import { assembleTaskDispatch, type DispatchAssemblyPorts } from "./dispatch";

// Only a command that parses is recorded as an operation; both reach the same
// lazily built command owner.

function fixture() {
  const recorded: unknown[] = [];
  const desktopAdmission = vi.fn(() => ({
    closed: () => true,
    engineDown: () => false,
  }));
  const operationsStore = vi.fn(() => ({
    begin: (input: unknown) => {
      recorded.push(input);
      return Promise.resolve(null);
    },
  }));
  const { runProductTaskCommand } = assembleTaskDispatch({
    taskFailure: (error: string) => ({ ok: false, error }),
    desktopAdmission,
    operationsStore,
    // What a command reads before its refusal: Go judges it, and here refuses
    // it as a closed desktop's.
    taskMutations: new TaskMutationGate(),
    writable: () => true,
    chatGptTaskAdmissionReady: () => true,
    chatGptRoute: () => ({}),
    owner: {
      steps: async () => ({
        status: "refused",
        code: "TASK_OPERATION_IN_PROGRESS",
      }),
    },
    native: {},
  } as unknown as DispatchAssemblyPorts);
  return {
    runProductTaskCommand,
    desktopAdmission,
    operationsStore,
    recorded,
  };
}

describe("task dispatch assembly", () => {
  it("builds nothing until a command arrives", () => {
    const { desktopAdmission, operationsStore } = fixture();
    expect(desktopAdmission).not.toHaveBeenCalled();
    expect(operationsStore).not.toHaveBeenCalled();
  });

  it("runs an unparsed command without an operation record", async () => {
    const { runProductTaskCommand, operationsStore, desktopAdmission } =
      fixture();
    await expect(runProductTaskCommand({ kind: "nothing" })).resolves.toEqual(
      expect.objectContaining({ ok: false }),
    );
    await runProductTaskCommand(null);
    expect(operationsStore).not.toHaveBeenCalled();
    expect(desktopAdmission).toHaveBeenCalledTimes(1);
  });

  it("asks for the operations store for a command that parses", async () => {
    const {
      runProductTaskCommand,
      operationsStore,
      recorded,
      desktopAdmission,
    } = fixture();
    await expect(
      runProductTaskCommand({ kind: "task.create-chatgpt" }),
    ).resolves.toEqual({ ok: false, error: "TASK_OPERATION_IN_PROGRESS" });
    expect(operationsStore).toHaveBeenCalledTimes(1);
    expect(recorded).toHaveLength(1);
    expect(recorded[0]).toMatchObject({ kind: "task.task.create-chatgpt" });
    await runProductTaskCommand(null);
    expect(desktopAdmission).toHaveBeenCalledTimes(1);
  });
});
