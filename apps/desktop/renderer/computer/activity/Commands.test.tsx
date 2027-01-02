import { act, createRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { AskCommands } from "../../../ipc/computer/commands";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { Activity } from "./Activity";
import { Commands } from "./Commands";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const host = document.createElement("div");
let root: Root;
const row = {
  commandId: "a",
  text: "npm run build",
  folder: "/work",
  state: "running",
  startedAt: "1000",
  canStop: true,
};
const list = { commands: [row], more: false };
const button = () => host.querySelector("button");
beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(135000);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  vi.restoreAllMocks();
  vi.useRealTimers();
});
function pendingAnswer() {
  let resolve!: (value: unknown) => void;
  const promise = new Promise((answer) => {
    resolve = answer;
  });
  return { promise, resolve };
}

async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

it("renders nothing until a command appears and ticks outside the status", async () => {
  const ask = vi
    .fn()
    .mockResolvedValueOnce({ commands: [], more: false })
    .mockResolvedValue({ ...list, more: true });
  await act(async () => root.render(<Commands ask={ask} />));
  expect(host.childElementCount).toBe(0);
  await advance(1999);
  expect(ask).toHaveBeenCalledTimes(1);
  await advance(1);
  expect(host.querySelector("h2")?.textContent).toBe("Running commands");
  expect(host.querySelector("code")?.title).toBe(row.text);
  expect(host.textContent).toContain(row.folder);
  expect(host.textContent).toContain(
    "More commands are running than are shown here.",
  );
  expect(host.textContent).toContain("2 min 16 s");
  await advance(1000);
  expect(host.textContent).toContain("2 min 17 s");
  await advance(3 * 3600_000);
  expect(host.textContent).toContain("3 h 2 min");
  expect(host.querySelector('[role="status"]')?.textContent).toBe("Running");
  expect(button()?.getAttribute("aria-label")).toBe("Stop npm run build");
});

it("shows every state and offers a named stop for a hidden command", async () => {
  const commands = [
    "running",
    "stopping",
    "requested",
    "exited",
    "unknown",
  ].map((state) => ({
    commandId: state,
    startedAt: "1",
    state,
    canStop: state === "running",
  }));
  await act(async () =>
    root.render(
      <Commands ask={vi.fn().mockResolvedValue({ commands, more: false })} />,
    ),
  );
  expect(
    [...host.querySelectorAll('[role="status"]')].map(
      (node) => node.textContent,
    ),
  ).toEqual([
    "Running",
    "Stopping…",
    "Stop requested",
    "Ended, but something it started may still be running",
    "Farol does not know whether it is still running",
  ]);
  expect(host.querySelector("code")?.textContent).toBe("Command hidden");
  expect(host.querySelectorAll("button")).toHaveLength(1);
  expect(button()?.getAttribute("aria-label")).toBe(
    "Stop Command hidden, running",
  );
});

it("keeps the stop closed through a stale read and queues a fresh read after the answer", async () => {
  const stale = pendingAnswer();
  const fresh = pendingAnswer();
  const stop = pendingAnswer();
  const ask = vi
    .fn()
    .mockResolvedValueOnce(list)
    .mockReturnValueOnce(stop.promise)
    .mockReturnValueOnce(stale.promise)
    .mockReturnValueOnce(fresh.promise);
  await act(async () => root.render(<Commands ask={ask} />));
  const press = button()!;
  act(() => {
    press.click();
    press.click();
  });
  expect(ask).toHaveBeenCalledTimes(2);
  expect(ask).toHaveBeenLastCalledWith({ kind: "stop", commandId: "a" });
  expect(host.textContent).toContain("Stopping…");
  await advance(6000);
  await act(async () => stop.resolve({ ended: true }));
  expect(ask).toHaveBeenCalledTimes(3);
  await act(async () => stale.resolve(list));
  expect(ask).toHaveBeenCalledTimes(4);
  expect(ask).toHaveBeenLastCalledWith({ kind: "list" });
  expect(button()).toBeNull();
  await act(async () => fresh.resolve({ commands: [], more: false }));
  expect(host.childElementCount).toBe(0);
});

it("allows a new press only once a new list follows a lost answer", async () => {
  const fresh = pendingAnswer();
  const ask = vi
    .fn()
    .mockResolvedValueOnce(list)
    .mockRejectedValueOnce(new Error("lost"))
    .mockReturnValueOnce(fresh.promise)
    .mockResolvedValueOnce({ ended: false })
    .mockResolvedValueOnce({
      commands: [{ ...row, state: "requested", canStop: false }],
      more: false,
    });
  await act(async () => root.render(<Commands ask={ask} />));
  await act(async () => button()!.click());
  expect(host.textContent).toContain("Farol could not confirm the stop.");
  expect(button()).toBeNull();
  expect(ask).toHaveBeenCalledTimes(3);
  await act(async () => fresh.resolve(list));
  await act(async () => button()!.click());
  expect(ask.mock.calls.map(([request]) => request.kind)).toEqual([
    "list",
    "stop",
    "list",
    "stop",
    "list",
  ]);
  expect(host.textContent).toContain("Stop requested");
  expect(button()).toBeNull();
});

it("retains rows without buttons until reading recovers", async () => {
  const ask = vi
    .fn()
    .mockResolvedValueOnce(list)
    .mockResolvedValueOnce(null)
    .mockResolvedValue(list);
  await act(async () => root.render(<Commands ask={ask} />));
  await advance(2000);
  expect(host.textContent).toContain(row.text);
  expect(host.textContent).toContain(
    "Farol cannot read the running commands right now.",
  );
  expect(button()).toBeNull();
  await advance(2000);
  expect(button()).toBeTruthy();
});

it("reads on visibility, waits for completion and stops on unmount", async () => {
  const visibility = vi
    .spyOn(document, "visibilityState", "get")
    .mockReturnValue("hidden");
  const pending = pendingAnswer();
  const ask = vi
    .fn()
    .mockReturnValueOnce(pending.promise)
    .mockResolvedValue(list);
  await act(async () => root.render(<Commands ask={ask} />));
  await advance(5000);
  expect(ask).not.toHaveBeenCalled();
  visibility.mockReturnValue("visible");
  document.dispatchEvent(new Event("visibilitychange"));
  await advance(5000);
  expect(ask).toHaveBeenCalledTimes(1);
  await act(async () => pending.resolve(list));
  await advance(1999);
  expect(ask).toHaveBeenCalledTimes(1);
  await advance(1);
  expect(ask).toHaveBeenCalledTimes(2);
  visibility.mockReturnValue("hidden");
  document.dispatchEvent(new Event("visibilitychange"));
  await advance(5000);
  expect(ask).toHaveBeenCalledTimes(2);
  visibility.mockReturnValue("visible");
  await act(async () => {
    document.dispatchEvent(new Event("visibilitychange"));
  });
  expect(ask).toHaveBeenCalledTimes(3);
  act(() => root.render(null));
  document.dispatchEvent(new Event("visibilitychange"));
  await advance(5000);
  expect(ask).toHaveBeenCalledTimes(3);
});

it("keeps one command section above both Activity views while the runtime is ready", async () => {
  const commands = vi.fn().mockResolvedValue(list);
  const facade = { commands } as unknown as RendererFacade;
  const heading = createRef<HTMLHeadingElement>();
  async function show(over: Record<string, unknown>) {
    const snapshot = {
      status: "current",
      runtime: "ready",
      overlay: "none",
      sidebar: "expanded",
      activity: [],
      destination: { area: "activity" },
      tasks: { tasks: [] },
      ...over,
    } as unknown as WindowSnapshot;
    await act(async () =>
      root.render(
        <Activity
          snapshot={snapshot}
          facade={facade}
          filter="all"
          onFilter={vi.fn()}
          showList
          heading={heading}
        />,
      ),
    );
  }
  await show({ runtime: "offline" });
  expect(commands).not.toHaveBeenCalled();
  await show({});
  expect(host.firstElementChild?.className).toBe("activity-commands");
  expect(host.querySelector(".activity-empty")).toBeTruthy();
  await show({ activityDiagnostics: {} });
  expect(host.firstElementChild?.className).toBe("activity-commands");
  expect(host.querySelector(".operations-activity")).toBeTruthy();
  expect(commands).toHaveBeenCalledTimes(1);
});

it("tells commands with the same text apart and stops the one that was pressed", async () => {
  const twin = { ...row, text: undefined };
  const ask = vi
    .fn()
    .mockResolvedValueOnce({
      commands: [
        { ...twin, commandId: "first" },
        { ...twin, commandId: "second" },
        { ...row, commandId: "third" },
      ],
      more: false,
    })
    .mockResolvedValue({ ended: false });
  await act(async () => root.render(<Commands ask={ask} />));
  const buttons = [...host.querySelectorAll("button")];
  expect(buttons.map((item) => item.getAttribute("aria-label"))).toEqual([
    "Stop Command hidden, first",
    "Stop Command hidden, second",
    `Stop ${row.text}`,
  ]);
  expect(host.textContent).toContain("second");
  expect(host.textContent).not.toContain("third");
  await act(async () => buttons[1]!.click());
  expect(ask).toHaveBeenNthCalledWith(2, {
    kind: "stop",
    commandId: "second",
  });
});

it("says that the commands cannot be read, even with no command to show", async () => {
  const empty = { commands: [], more: false };
  const ask = vi
    .fn()
    .mockResolvedValueOnce(null)
    .mockResolvedValueOnce(empty)
    .mockRejectedValueOnce(new Error("gone"))
    .mockResolvedValue(empty);
  const warning = "Farol cannot read the running commands right now.";
  await act(async () => root.render(<Commands ask={ask} />));
  expect(host.textContent).toContain(warning);
  await advance(2000);
  expect(host.childElementCount).toBe(0);
  await advance(2000);
  expect(host.textContent).toContain(warning);
  await advance(2000);
  expect(host.childElementCount).toBe(0);
});

it("stops each client's command when the two IDs match", async () => {
  const client = "claude-local";
  const commands = [row, { ...row, client }];
  const ask = vi.fn(async (request: Parameters<AskCommands>[0]) =>
    request.kind === "list"
      ? { commands: [...commands], more: false }
      : { ended: true, ...(request.client && { client: request.client }) },
  );
  await act(async () => root.render(<Commands ask={ask} />));
  expect(host.textContent).toContain("Claude");
  const stops = host.querySelectorAll("button");
  expect(stops).toHaveLength(2);
  expect(stops[0]?.getAttribute("aria-label")).not.toContain("Claude");
  expect(stops[1]?.getAttribute("aria-label")).toContain("Claude");
  commands.reverse();
  await advance(2000);
  expect(host.querySelectorAll("button")[0]).toBe(stops[1]);
  for (const stop of stops) await act(async () => stop.click());
  expect(
    ask.mock.calls
      .map(([value]) => value)
      .filter(({ kind }) => kind === "stop"),
  ).toEqual([
    { kind: "stop", commandId: row.commandId },
    { kind: "stop", commandId: row.commandId, client },
  ]);
});
