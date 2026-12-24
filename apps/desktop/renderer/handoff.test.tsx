import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { fakeHandoff, handoffTask } from "../../../tests/fixtures/handoff-port";
import {
  activity,
  cleanup,
  connection,
  folders,
  handoffWindow,
  workspaceId,
} from "../../../tests/renderer/handoff-window";

afterEach(async () => {
  await cleanup();
  vi.useRealTimers();
});

const note =
  "Neither disconnecting ChatGPT nor turning coding tasks off stops running work.";
const sentence =
  "For 12 hours, ChatGPT can start Codex tasks that write only in this folder, with no network, and Codex asks you for approvals in Codex.";
const change = (input: HTMLInputElement) => act(async () => input.click());
const pass = (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

describe("the shipped window, where nothing serves coding tasks", () => {
  it.each([
    ["the main process's own answer", undefined],
    ["a call that fails", () => Promise.reject(new Error("no handler"))],
    ["an answer it cannot read", () => Promise.resolve({ nonsense: true })],
  ])("shows nothing of them after %s", async (_name, send) => {
    const w = await handoffWindow(send ? { send } : {});
    for (const place of [
      { area: "home" },
      { area: "chatgpt" },
      activity,
      folders,
      connection,
      { area: "setup", setupStep: "overview" },
      { area: "settings", page: "general" },
    ] as const) {
      await w.go(place);
      expect(w.host.textContent).not.toMatch(/[Cc]oding task|[Ss]top.+work/u);
      expect(w.host.querySelector("[class^=handoff]")).toBeNull();
    }
    expect(w.handoff).toHaveBeenCalledWith({ kind: "read" });
  });
});

describe("the folder's control", () => {
  it("is off, asks once, and turns off again in one click", async () => {
    const { port } = fakeHandoff();
    const w = await handoffWindow({ port });
    await w.go(folders);
    expect(w.switch_()!.checked).toBe(false);
    await change(w.switch_()!);
    const sheet = () => w.host.querySelector("dialog");
    expect(sheet()!.textContent).toContain(sentence);
    expect(sheet()!.textContent).toContain(
      "ChatGPT sees their final answers, and the commands, exit codes and",
    );
    await w.press("Cancel");
    expect(sheet()).toBeNull();
    expect(port.allow).not.toHaveBeenCalled();

    await change(w.switch_()!);
    await w.press("Allow");
    expect(port.allow.mock.calls).toEqual([[workspaceId]]);
    expect(w.switch_()!.checked).toBe(true);
    expect(w.main().textContent).toMatch(
      /Until .*\d\d.*: writes only in this folder, no network, and Codex asks you for approvals in Codex\./u,
    );

    await change(w.switch_()!);
    expect(sheet()).toBeNull();
    expect(port.revoke).toHaveBeenCalledTimes(1);
    expect(w.switch_()!.checked).toBe(false);
  });

  it("needs a folder ChatGPT may write in, but turns off whatever the access", async () => {
    const { port, state } = fakeHandoff();
    const w = await handoffWindow({ port, access: "read" });
    await w.go(folders);
    expect(w.switch_()!.disabled).toBe(true);
    expect(w.main().textContent).toContain("Needs Read & write access.");
    state.allowed = {
      workspaceId,
      until: new Date(Date.now() + 3_600_000).toISOString(),
    };
    await w.go(activity);
    await w.go(folders);
    expect(w.switch_()!.disabled).toBe(false);
  });

  it.each([
    ["HANDOFF_CODEX_UNAVAILABLE", "Not turned on: Farol cannot reach Codex."],
    ["HANDOFF_FOLDER_REFUSED", "Not turned on: Farol cannot use this folder."],
  ] as const)("says %s plainly and stays off", async (code, text) => {
    const { port } = fakeHandoff();
    port.allow.mockResolvedValueOnce(code);
    const w = await handoffWindow({ port });
    await w.go(folders);
    await change(w.switch_()!);
    await w.press("Allow");
    expect(w.main().textContent).toContain(text);
    expect(w.switch_()!.checked).toBe(false);
  });

  it("reads what became of a lost change and does not send it again", async () => {
    const { port } = fakeHandoff();
    port.allow.mockRejectedValueOnce(new Error("lost"));
    const w = await handoffWindow({ port });
    await w.go(folders);
    const reads = port.view.mock.calls.length;
    await change(w.switch_()!);
    await w.press("Allow");
    expect(port.allow).toHaveBeenCalledTimes(1);
    expect(port.view.mock.calls.length).toBeGreaterThan(reads);
    expect(w.main().textContent).toContain(
      "Farol does not know whether this was saved.",
    );
  });

  it("goes off by itself when the permission ends", async () => {
    vi.useFakeTimers();
    const { port, state } = fakeHandoff({
      allowed: {
        workspaceId,
        until: new Date(Date.now() + 60_000).toISOString(),
      },
    });
    const w = await handoffWindow({ port });
    await w.go(folders);
    expect(w.switch_()!.checked).toBe(true);
    const reads = port.view.mock.calls.length;
    await pass(62_000);
    expect(port.view.mock.calls.length).toBeGreaterThan(reads);
    // The clock alone ends it, whatever the engine still reports.
    expect(state.allowed).not.toBeNull();
    expect(w.switch_()!.checked).toBe(false);
  });

  it("keeps what it last read and can still turn off when reading fails", async () => {
    const { port } = fakeHandoff({
      allowed: {
        workspaceId,
        until: new Date(Date.now() + 3_600_000).toISOString(),
      },
    });
    const w = await handoffWindow({ port });
    await w.go(folders);
    port.view.mockRejectedValue(new Error("lost"));
    await change(w.switch_()!);
    expect(port.revoke).toHaveBeenCalledTimes(1);
    expect(w.switch_()!.checked).toBe(true);
    await change(w.switch_()!);
    expect(port.revoke).toHaveBeenCalledTimes(2);
  });

  it("offers to turn off where the permission was never read", async () => {
    const { port } = fakeHandoff();
    port.view.mockRejectedValue(new Error("lost"));
    const w = await handoffWindow({ port });
    await w.go(folders);
    expect(w.switch_()).toBeNull();
    expect(w.main().textContent).toContain("Coding tasks could not be read.");
    await w.press("Turn coding tasks off");
    expect(port.revoke).toHaveBeenCalledTimes(1);
  });

  it("takes its question away when the engine stops, and waits", async () => {
    const { port } = fakeHandoff();
    const w = await handoffWindow({ port });
    await w.go(folders);
    await change(w.switch_()!);
    expect(w.host.querySelector("dialog")).not.toBeNull();
    await w.stopEngine();
    expect(w.host.querySelector("dialog")).toBeNull();
    expect(w.switch_()!.disabled).toBe(true);
  });
});

describe("the list of started tasks", () => {
  const several = () =>
    fakeHandoff({
      tasks: [
        handoffTask(1),
        handoffTask(2, { canStop: false }),
        handoffTask(3, { lifecycle: "outcome_unknown", pending: "create" }),
        ...[4, 5, 6, 7, 8, 9].map((number) =>
          handoffTask(number, {
            lifecycle: "completed",
            folder: `Done ${number}`,
          }),
        ),
      ],
    });

  it("says of each its folder, state, start and last sight", async () => {
    const { port } = several();
    const w = await handoffWindow({ port });
    await w.go(activity);
    const rows = w.rows();
    // Every one that may be at work, and the latest five that are not.
    expect(rows).toHaveLength(8);
    expect(rows[0]).toMatch(/^ProjectRunningstarted .+ · last seen .+Stop$/u);
    expect(rows[1]).toContain("Stop it in Codex.");
    expect(rows[2]).toContain("Unknown");
    expect(rows[2]).toContain(
      "Farol cannot tell whether this task is running. Look in Codex. No new task starts in this folder meanwhile.",
    );
    expect(rows[3]).toContain("Done 4Finished");
    expect(w.main().textContent).not.toContain("Done 9");
    expect(w.main().textContent).toContain(note);
    expect(
      [...w.main().querySelectorAll(".handoff-tasks button")].map(
        (item) => item.textContent,
      ),
    ).toEqual(["Stop"]);
  });

  it("names a folder by its last part and says no time it has none of", async () => {
    const { port } = fakeHandoff({
      tasks: [
        handoffTask(1, {
          folder: "/Users/owner/work/shop",
          startedAt: undefined,
          seenAt: undefined,
        }),
        handoffTask(2, { startedAt: undefined }),
      ],
    });
    const w = await handoffWindow({ port });
    await w.go(activity);
    expect(w.rows()[0]).toBe("shopRunningStop");
    expect(w.rows()[1]).toMatch(/^ProjectRunninglast seen .+Stop$/u);
    expect(w.main().querySelector("[title='/Users/owner/work/shop']")).not.toBe(
      null,
    );
  });

  it("says that Codex reported an end and offers no stop", async () => {
    const { port } = fakeHandoff({
      tasks: [
        handoffTask(1, { reportedLifecycle: "completed", canStop: false }),
        handoffTask(2, {
          lifecycle: "outcome_unknown",
          reportedLifecycle: "interrupted",
          canStop: false,
        }),
      ],
    });
    const w = await handoffWindow({ port });
    await w.go(activity);
    expect(w.rows()[0]).toContain("ProjectCodex reported it finished");
    expect(w.rows()[1]).toContain("ProjectCodex reported it stopped");
    expect(w.main().textContent).not.toContain("cannot tell");
    expect(w.main().textContent).not.toContain("Stop it in Codex.");
    expect(w.main().querySelectorAll(".handoff-tasks button")).toHaveLength(0);
  });

  it("stops once and tells asked, taken and ended apart", async () => {
    vi.useFakeTimers();
    const { port, state } = fakeHandoff({ tasks: [handoffTask(1)] });
    const w = await handoffWindow({ port });
    await w.go(activity);
    await w.press("Stop");
    expect(port.stop.mock.calls).toEqual([
      [handoffTask(1).taskId, "dispatch-1"],
    ]);
    expect(w.rows()[0]).toContain("Stop: asked, not confirmed yet.");
    expect(w.button("Stop")).toBeUndefined();

    state.tasks[0]!.cancelRequested = true;
    await pass(5_000);
    expect(w.rows()[0]).toContain("Stop: asked, taken.");

    delete state.tasks[0]!.pending;
    state.tasks[0]!.lifecycle = "interrupted";
    await pass(5_000);
    expect(w.rows()[0]).toContain("Stopped");
    expect(w.rows()[0]).toContain("Stop: asked, taken, ended.");

    // Nothing may change any more, so nothing is read again.
    const reads = port.view.mock.calls.length;
    await pass(60_000);
    expect(port.view).toHaveBeenCalledTimes(reads);
  });

  it("does not know what a lost stop did", async () => {
    const { port } = fakeHandoff({ tasks: [handoffTask(1)] });
    port.stop.mockRejectedValueOnce(new Error("lost"));
    const w = await handoffWindow({ port });
    await w.go(activity);
    await w.press("Stop");
    expect(port.stop).toHaveBeenCalledTimes(1);
    expect(w.rows()[0]).toContain(
      "Farol does not know whether Codex took the stop. Look in Codex.",
    );
  });

  it("keeps the last list when a read fails, and offers no Stop over a stopped engine", async () => {
    vi.useFakeTimers();
    const { port } = fakeHandoff({ tasks: [handoffTask(1)] });
    const w = await handoffWindow({ port });
    await w.go(activity);
    port.view.mockRejectedValue(new Error("lost"));
    await pass(5_000);
    expect(w.rows()).toHaveLength(1);
    expect(w.main().textContent).toContain("Coding tasks could not be read.");
    await w.stopEngine();
    await pass(5_000);
    expect(w.button("Stop")).toBeUndefined();
    expect(w.rows()[0]).toContain("Stop it in Codex.");
    expect(w.main().textContent).not.toContain("could not be read");
  });

  it("is not there when no task was ever started", async () => {
    const { port } = fakeHandoff();
    const w = await handoffWindow({ port });
    await w.go(activity);
    expect(w.host.querySelector("[aria-label='Coding tasks']")).toBeNull();
  });
});

describe("disconnecting ChatGPT", () => {
  it.each([
    ["a task is at work", [handoffTask(1)], true],
    ["none is", [handoffTask(1, { lifecycle: "completed" })], false],
  ])("says what it leaves running when %s", async (_name, tasks, said) => {
    const { port } = fakeHandoff({ tasks });
    const w = await handoffWindow({ port });
    await w.go(connection);
    expect(w.button("Disconnect")).toBeDefined();
    expect(w.main().textContent!.includes(note)).toBe(said);
  });
});
