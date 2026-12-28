import { expect, it, vi } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { activateTask, type ActivatePort } from "./activate";

const listed = { taskId: "t", sessionId: "s", turnId: "u" };
const snapshot = (change: object = {}) =>
  ({
    status: "current",
    runtime: "ready",
    tasks: { tasks: [{ ...listed, agent: { observation: "live" } }] },
    ...change,
  }) as unknown as WindowSnapshot;

function port(...reads: WindowSnapshot[]) {
  const f = {
    getSnapshot: vi.fn(() => reads.shift()!),
    navigate: vi.fn(),
    task: vi.fn(async () => undefined),
  };
  return { f, port: f as unknown as ActivatePort };
}

it("shows the task, reads again and activates it", () => {
  const { f, port: p } = port(snapshot(), snapshot());
  activateTask(p, listed);
  expect(f.navigate).toHaveBeenCalledWith({ area: "chatgpt", taskId: "t" });
  expect(f.task).toHaveBeenCalledWith(
    { kind: "task.activate", taskId: "t" },
    "activate:t",
  );
});

it.each([
  ["a stale window", { status: "stale" }],
  ["a runtime not ready", { runtime: "starting" }],
  ["a removed task", { tasks: { tasks: [] } }],
  [
    "another turn",
    { tasks: { tasks: [{ ...listed, turnId: "v", agent: {} }] } },
  ],
  ["no agent", { tasks: { tasks: [listed] } }],
  [
    "an unavailable observation",
    {
      tasks: {
        tasks: [{ ...listed, agent: { observation: "unavailable" } }],
      },
    },
  ],
])("does nothing over %s, at either read", (_name, change) => {
  const before = port(snapshot(change));
  activateTask(before.port, listed);
  expect(before.f.navigate).not.toHaveBeenCalled();
  expect(before.f.task).not.toHaveBeenCalled();
  const after = port(snapshot(), snapshot(change));
  activateTask(after.port, listed);
  expect(after.f.navigate).toHaveBeenCalledOnce();
  expect(after.f.task).not.toHaveBeenCalled();
});
