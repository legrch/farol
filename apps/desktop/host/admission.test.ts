import { describe, expect, it, vi } from "vitest";
import {
  DesktopAdmission,
  handedOffBlocker,
  type DesktopPendingWork,
} from "./admission";
import type { DesktopFactsOwner } from "./facts";

function fixture() {
  const flags = {
    chatGptReadonlyTask: false,
    directChatStart: false,
    workspaceEdit: false,
    codexAgent: false,
    hostCheck: false,
    connectorStart: false,
    engineRestart: false,
    engineDown: false,
  };
  const pending = Object.fromEntries(
    Object.keys(flags).map((key) => [
      key,
      () => flags[key as keyof typeof flags],
    ]),
  ) as DesktopPendingWork;
  const told: object[] = [];
  const hurried = { count: 0 };
  const leave = vi.fn(async () => undefined);
  const facts = {
    // What a push made at this moment would say.
    changed: vi.fn(async () => {
      told.push({
        quit: admission.quitInProgress,
        update: admission.installedUpdateAdmission,
        requests: admission.configurationRequests,
      });
      return true;
    }),
    enter: vi.fn<DesktopFactsOwner["enter"]>(async () => ({
      entered: true,
      leave,
    })),
  };
  const admission: DesktopAdmission = new DesktopAdmission(
    pending,
    facts,
    () => {
      hurried.count += 1;
      return () => {
        hurried.count -= 1;
      };
    },
  );
  return { admission, flags, facts, told, leave, hurried };
}

it("holds an update back for a handed-off task that is unfinished or not known", () => {
  expect(handedOffBlocker("some")).toBe("UPDATE_TASK_ROUTE_NEEDS_DRAIN");
  expect(handedOffBlocker("unknown")).toBe("UPDATE_TASK_ROUTE_NEEDS_DRAIN");
  expect(handedOffBlocker("none")).toBeNull();
  // An engine that says nothing of them.
  expect(handedOffBlocker(undefined)).toBeNull();
});

describe("DesktopAdmission", () => {
  it("hurries slow effects for an update until it is released, and for Quit for good", () => {
    const { admission, hurried } = fixture();
    const update = admission.enterUpdate()!;
    expect(admission.enterUpdate()).toBeNull();
    expect(hurried.count).toBe(1);
    update.release();
    update.release();
    expect(hurried.count).toBe(0);
    admission.beginQuit();
    admission.enterUpdate()!.release();
    expect(hurried.count).toBe(1);
  });

  it("keeps Quit latched after its original update preparation releases", () => {
    const { admission } = fixture();
    admission.beginQuit();
    const update = admission.enterUpdate();
    expect(update).not.toBeNull();
    update!.release();
    expect(admission.closed()).toBe(true);
    expect(admission.quitInProgress).toBe(true);
    expect(admission.installedUpdateAdmission).toBe(false);
    expect(admission.updateBlocker(false)).toBe("UPDATE_WORK_PENDING");
    expect(admission.updateBlocker(true)).toBeNull();
  });

  it.each([
    "chatgpt-task",
    "connector-task",
    "codex-host-task",
    "workspace-mutation",
  ] as const)(
    "refuses new %s work while update or Quit closes admission",
    (kind) => {
      const { admission } = fixture();
      const update = admission.enterUpdate()!;
      expect(admission.acquire(kind)).toBeNull();
      update.release();
      const admitted = admission.acquire(kind)!;
      expect(admitted).not.toBeNull();
      admission.beginQuit();
      admitted.release();
      expect(admission.acquire(kind)).toBeNull();
    },
  );

  it("holds already-admitted Setup dispatch without reopening Quit or Update", () => {
    const { admission } = fixture();
    const update = admission.enterUpdate()!;
    admission.beginQuit();
    const setup = admission.reserveAdmitted("connector-task");
    expect(admission.closed()).toBe(true);
    expect(admission.acquire("chatgpt-task")).toBeNull();
    expect(() => admission.reserveAdmitted("connector-task")).toThrow(
      "DESKTOP_WORK_ALREADY_RESERVED",
    );
    setup.release();
    expect(admission.installedUpdateAdmission).toBe(true);
    update.release();
    expect(admission.quitInProgress).toBe(true);
  });

  it("does not let a retired handle release a successor reservation", () => {
    const { admission } = fixture();
    const first = admission.acquire("connector-task", "manual-diagnostic")!;
    expect(admission.acquire("connector-task")).toBeNull();
    expect(admission.connectorTaskAdmissionPurpose).toBe("manual-diagnostic");
    first.release();
    const second = admission.acquire("connector-task", "manual-diagnostic")!;
    first.release();
    expect(admission.occupied("connector-task")).toBe(true);
    expect(admission.connectorTaskAdmissionPurpose).toBe("manual-diagnostic");
    second.release();
    expect(admission.connectorTaskAdmissionPurpose).toBeNull();
  });

  it("does not let a retired update handle reopen a successor update", () => {
    const { admission } = fixture();
    const first = admission.enterUpdate()!;
    expect(admission.enterUpdate()).toBeNull();
    first.release();
    const second = admission.enterUpdate()!;
    first.release();
    expect(admission.closed()).toBe(true);
    second.release();
    expect(admission.closed()).toBe(false);
  });

  it.each([
    "chatGptReadonlyTask",
    "directChatStart",
    "workspaceEdit",
    "codexAgent",
    "hostCheck",
    "engineRestart",
  ] as const)("prioritizes pending %s over connector activity", (key) => {
    const { admission, flags } = fixture();
    flags[key] = true;
    flags.connectorStart = true;
    expect(admission.updateBlocker(true)).toBe("UPDATE_WORK_PENDING");
    flags[key] = false;
    expect(admission.updateBlocker(true)).toBe("UPDATE_CONNECTOR_ACTIVE");
  });

  it("is closed while the engine is not there, which is no leaving", () => {
    const { admission, flags } = fixture();
    expect(admission.closed()).toBe(false);
    flags.engineDown = true;
    expect(admission.closed()).toBe(true);
    expect(admission.acquire("chatgpt-task")).toBeNull();
    expect(admission.leaving()).toBe(false);
    // It blocks no update by itself; Go, which an update has to hold, does.
    expect(admission.updateBlocker(true)).toBeNull();
    flags.engineDown = false;
    expect(admission.closed()).toBe(false);
    admission.beginQuit();
    expect(admission.leaving()).toBe(true);
    expect(admission.engineDown()).toBe(false);
  });

  it("is working while a request or a piece of work it admitted is open", async () => {
    const { admission } = fixture();
    expect(admission.working()).toBe(false);
    const work = admission.acquire("chatgpt-task")!;
    expect(admission.working()).toBe(true);
    work.release();
    expect(admission.working()).toBe(false);
    await admission.withConfigurationRequest(async () => {
      expect(admission.working()).toBe(true);
    });
    expect(admission.working()).toBe(false);
  });

  it.each(["chatgpt-task", "workspace-mutation", "codex-host-task"] as const)(
    "leaves it to Go that %s keeps an update back, until Go heard of its end",
    async (kind) => {
      const { admission, facts, leave } = fixture();
      let answered!: () => void;
      leave.mockImplementation(
        () =>
          new Promise<undefined>((resolve) => {
            answered = () => resolve(undefined);
          }),
      );
      const work = admission.acquire(kind)!;
      expect(facts.enter).toHaveBeenCalledExactlyOnceWith(kind);
      expect(admission.updateBlocker(true)).toBeNull();
      // Go still has it: the question of an update is not put off for it.
      await admission.settled();
      expect(leave).not.toHaveBeenCalled();
      work.release();
      const settled = vi.fn();
      const asking = admission.settled().then(settled);
      await vi.waitFor(() => expect(leave).toHaveBeenCalledOnce());
      await new Promise((resolve) => setImmediate(resolve));
      expect(settled).not.toHaveBeenCalled();
      answered();
      await asking;
      await admission.settled();
      expect(leave).toHaveBeenCalledOnce();
    },
  );

  it("tells Go of the end of work that yields before an update asks", async () => {
    const { admission, leave } = fixture();
    const work = admission.reserveAdmitted("codex-host-task", null, true);
    await admission.settled();
    expect(leave).toHaveBeenCalledOnce();
    // It still runs here, and none of its kind begins beside it.
    expect(admission.occupied("codex-host-task")).toBe(true);
    work.release();
    await admission.settled();
    expect(leave).toHaveBeenCalledOnce();
    expect(admission.occupied("codex-host-task")).toBe(false);
  });

  it("counts overlapping configuration requests through rejection", async () => {
    const { admission } = fixture();
    let finish!: () => void;
    const first = admission.withConfigurationRequest(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    await expect(
      admission.withConfigurationRequest(async () => {
        expect(admission.configurationRequests).toBe(2);
        throw new Error("controlled refusal");
      }),
    ).rejects.toThrow("controlled refusal");
    expect(admission.configurationRequests).toBe(1);
    expect(admission.updateBlocker(true)).toBe("UPDATE_WORK_PENDING");
    finish();
    await first;
    expect(admission.configurationRequests).toBe(0);
    expect(admission.updateBlocker(true)).toBeNull();
  });

  it("releases configuration admission after a synchronous throw", async () => {
    const { admission } = fixture();
    await expect(
      admission.withConfigurationRequest(() => {
        throw new Error("synchronous refusal");
      }),
    ).rejects.toThrow("synchronous refusal");
    expect(admission.configurationRequests).toBe(0);
  });
});

describe("what Go is told of the desktop's work", () => {
  it("hears of Quit, an update and the first and last request as they change", async () => {
    const { admission, told } = fixture();
    await admission.withConfigurationRequest(() =>
      admission.withConfigurationRequest(async () => undefined),
    );
    admission.enterUpdate()!.release();
    admission.beginQuit();
    const idle = { quit: false, update: false, requests: 0 };
    expect(told).toEqual([
      { ...idle, requests: 1 },
      idle,
      { ...idle, update: true },
      idle,
      { ...idle, quit: true },
    ]);
  });

  it("asks Go for a task as it is reserved, and leaves it once", async () => {
    const { admission, facts, leave } = fixture();
    const reservation = admission.acquire("chatgpt-task")!;
    expect(facts.enter).toHaveBeenCalledExactlyOnceWith("chatgpt-task");
    await expect(reservation.refusal()).resolves.toBeNull();
    reservation.release();
    reservation.release();
    await Promise.resolve();
    await Promise.resolve();
    expect(leave).toHaveBeenCalledTimes(1);
  });

  it("gives the work Go's refusal, and leaves nothing it never entered", async () => {
    const { admission, facts, leave } = fixture();
    facts.enter.mockResolvedValue({
      entered: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    const reservation = admission.reserveAdmitted("workspace-mutation");
    await expect(reservation.refusal()).resolves.toBe(
      "AUTHORITY_CHANGE_IN_PROGRESS",
    );
    reservation.release();
    await Promise.resolve();
    expect(leave).not.toHaveBeenCalled();
    expect(admission.occupied("workspace-mutation")).toBe(false);
  });

  it("keeps the connector's own task here", async () => {
    const { admission, facts } = fixture();
    const reservation = admission.reserveAdmitted("connector-task");
    await expect(reservation.refusal()).resolves.toBeNull();
    expect(facts.enter).not.toHaveBeenCalled();
  });
});
