import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { Agents } from "./agents";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("offers release only for the unresolved start, confirms once and keeps the uncertainty", async () => {
  const rootNode = document.createElement("div");
  const root = createRoot(rootNode);
  const taskId = "t-" + "1".repeat(24);
  const release = {
    taskId,
    operationId: "original",
    binding: "a".repeat(64),
    revision: "17",
  };
  const row = {
    taskId,
    folder: "/project",
    canStop: false,
    cancelRequested: false,
    lifecycle: "outcome_unknown",
    pending: "create",
  };
  const list = {
    rows: [
      { ...row, release },
      {
        ...row,
        taskId: "t-" + "2".repeat(24),
        pending: "message",
        lifecycle: "running",
        dispatchId: "live",
        canStop: true,
      },
      {
        ...row,
        taskId: "t-" + "3".repeat(24),
        pending: undefined,
        lifecycle: "completed",
      },
    ],
  };
  const ask = vi.fn(async (request: { kind: string }) =>
    request.kind === "list" ? list : { releasedAt: "2026-12-30T12:00:00.000Z" },
  );
  const confirm = vi
    .spyOn(window, "confirm")
    .mockReturnValueOnce(false)
    .mockReturnValue(true);
  try {
    await act(async () => root.render(<Agents ask={ask} />));
    const buttons = [...rootNode.querySelectorAll("button")];
    expect(buttons.map((b) => b.textContent)).toEqual([
      "Release folder",
      "Stop",
    ]);
    await act(async () => buttons[0]!.click());
    expect(ask).toHaveBeenCalledTimes(1);
    expect(confirm).toHaveBeenCalledWith(
      "Farol does not know whether this agent started. If it did, it may still be changing files in this folder. Release the folder anyway?",
    );
    await act(async () => buttons[0]!.click());
    expect(confirm).toHaveBeenCalledTimes(2);
    expect(ask).toHaveBeenCalledWith({ kind: "release", target: release });
    expect(rootNode.textContent).toContain(
      "Folder released. Whether the agent started is still unknown.",
    );
    expect(rootNode.textContent).not.toContain("Release folder");
  } finally {
    confirm.mockRestore();
    await act(async () => root.unmount());
  }
});

it("reads a saved release and offers only Stop when the turn is later seen", async () => {
  vi.useFakeTimers();
  const host = document.createElement("div");
  const root = createRoot(host);
  const taskId = "t-" + "4".repeat(24);
  const row = { taskId, folder: "/work", cancelRequested: false };
  const ask = vi
    .fn()
    .mockResolvedValueOnce({
      rows: [
        {
          ...row,
          lifecycle: "outcome_unknown",
          pending: "create",
          canStop: false,
          releasedAt: "2026-12-30T12:00:00Z",
        },
      ],
    })
    .mockResolvedValueOnce({
      rows: [
        { ...row, lifecycle: "running", dispatchId: "original", canStop: true },
      ],
    })
    .mockResolvedValue({ requested: true, ended: false });
  try {
    await act(async () => root.render(<Agents ask={ask} />));
    expect(host.textContent).toContain(
      "Folder released. Whether the agent started is still unknown.",
    );
    expect(host.querySelector("button")).toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10000);
    });
    expect(host.textContent).not.toContain("Folder released");
    const button = host.querySelector("button")!;
    expect(button.textContent).toBe("Stop");
    await act(async () => button.click());
    expect(ask).toHaveBeenLastCalledWith({
      kind: "stop",
      taskId,
      dispatchId: "original",
    });
    expect(host.textContent).toContain("Stop requested.");
  } finally {
    await act(async () => root.unmount());
    vi.useRealTimers();
  }
});
