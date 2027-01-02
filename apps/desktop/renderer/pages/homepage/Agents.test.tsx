import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { Agents } from "./Agents";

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

const taskId = "t-" + "5".repeat(24);
const agent = { taskId, folder: "/work", cancelRequested: false };
const waiting = {
  ...agent,
  lifecycle: "outcome_unknown",
  pending: "create",
  canStop: false,
  release: {
    taskId,
    operationId: "lost",
    binding: "b".repeat(64),
    revision: "5",
  },
};
const running = {
  ...agent,
  lifecycle: "running",
  dispatchId: "live",
  canStop: true,
};

async function poll() {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10000);
  });
}

it.each([
  ["release", waiting, "Release folder"],
  ["stop", running, "Stop"],
] as const)(
  "offers %s again only on a fresh unchanged list after refusal",
  async (kind, row, label) => {
    vi.useFakeTimers();
    const host = document.createElement("div");
    const root = createRoot(host);
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
    const ask = vi.fn(async (request: { kind: string }) =>
      request.kind === "list" ? { rows: [row] } : null,
    );
    try {
      await act(async () => root.render(<Agents ask={ask} />));
      await act(async () => host.querySelector("button")!.click());
      expect(host.querySelector("button")).toBeNull();
      await poll();
      expect(host.querySelector("button")?.textContent).toBe(label);
      expect(ask.mock.calls.filter(([r]) => r.kind === kind)).toHaveLength(1);
      await act(async () => host.querySelector("button")!.click());
      expect(ask.mock.calls.filter(([r]) => r.kind === kind)).toHaveLength(2);
    } finally {
      confirm.mockRestore();
      await act(async () => root.unmount());
      vi.useRealTimers();
    }
  },
);

it("waits for a post-action list and for Stop to return after a lost reply", async () => {
  vi.useFakeTimers();
  const host = document.createElement("div");
  const root = createRoot(host);
  let lose!: (reason: Error) => void;
  let finish!: (value: unknown) => void;
  const reply = new Promise((_, reject) => {
    lose = reject;
  });
  const stale = new Promise((resolve) => {
    finish = resolve;
  });
  const offered = { rows: [running] };
  const ask = vi
    .fn()
    .mockResolvedValueOnce(offered)
    .mockReturnValueOnce(reply)
    .mockReturnValueOnce(stale)
    .mockResolvedValueOnce({ rows: [{ ...running, canStop: false }] })
    .mockResolvedValueOnce(offered);
  try {
    await act(async () => root.render(<Agents ask={ask} />));
    await act(async () => host.querySelector("button")!.click());
    await poll();
    await act(async () => lose(new Error("lost")));
    await act(async () => finish(offered));
    expect(host.querySelector("button")).toBeNull();
    await poll();
    expect(host.querySelector("button")).toBeNull();
    await poll();
    expect(host.querySelector("button")?.textContent).toBe("Stop");
    expect(ask.mock.calls.filter(([r]) => r.kind === "stop")).toHaveLength(1);
  } finally {
    await act(async () => root.unmount());
    vi.useRealTimers();
  }
});

it("retains a lost release warning without controls until a valid list returns", async () => {
  vi.useFakeTimers();
  const host = document.createElement("div");
  const root = createRoot(host);
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  const list = {
    rows: [waiting, { ...running, taskId: "t-" + "6".repeat(24) }],
  };
  const ask = vi
    .fn()
    .mockResolvedValueOnce(null)
    .mockResolvedValueOnce(list)
    .mockRejectedValueOnce(new Error("lost"))
    .mockResolvedValueOnce(null)
    .mockResolvedValueOnce({ rows: [{}] })
    .mockResolvedValueOnce(list)
    .mockResolvedValueOnce({ rows: [] });
  try {
    await act(async () => root.render(<Agents ask={ask} />));
    expect(host.textContent).toBe("");
    await poll();
    await act(async () => host.querySelector("button")!.click());
    for (let i = 0; i < 2; i++) {
      await poll();
      expect(host.textContent).toContain(
        "Farol could not confirm the release.",
      );
      expect(
        host.textContent?.match(/Farol cannot read the agents right now\./g),
      ).toHaveLength(1);
      expect(host.querySelector("button")).toBeNull();
    }
    await poll();
    expect(host.textContent).not.toContain("cannot read");
    expect(host.querySelector("button")?.textContent).toBe("Release folder");
    expect(ask.mock.calls.filter(([r]) => r.kind === "release")).toHaveLength(
      1,
    );
    await poll();
    expect(host.textContent).toBe("");
  } finally {
    confirm.mockRestore();
    await act(async () => root.unmount());
    vi.useRealTimers();
  }
});
