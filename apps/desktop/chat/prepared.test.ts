import { describe, expect, it, vi } from "vitest";
import { done, preparedBridge, stands } from "../../../tests/support/prepared";
import { createCleanups } from "../host/cleanups";
import { createOperationLedger } from "./ledger";
import { createPreparedTasks, taskFailure, taskReason } from "./prepared";

const FAILED = "CHATGPT_TASK_JOURNAL_FAILED";
const operationId = "00000000-0000-4000-8000-000000000001";
const command = { operationId, kind: "attachment", facts: { buildId: "b" } };
const refused = { status: "refused", code: FAILED };
const unknown = { status: "unknown", code: FAILED };

function make(go: ReturnType<typeof preparedBridge> | null) {
  const ledger = createOperationLedger(() => null);
  const cleanups = createCleanups();
  return {
    ledger,
    cleanups,
    tasks: createPreparedTasks(() => go, ledger, cleanups),
  };
}

const calls = {
  current: (t: ReturnType<typeof make>["tasks"]) =>
    t.current({ kind: "attachment", facts: { buildId: "b" } }),
  prepare: (t: ReturnType<typeof make>["tasks"]) => t.prepare(command as never),
  submit: (t: ReturnType<typeof make>["tasks"]) =>
    t.submit(operationId, { buildId: "b" }),
  cancel: (t: ReturnType<typeof make>["tasks"]) => t.cancel(operationId, false),
};

describe("the desktop's side of the prepared task", () => {
  it.each(Object.entries(calls))(
    "refuses a %s without a Go core",
    async (_name, call) => {
      expect(await call(make(null).tasks)).toEqual(refused);
    },
  );

  // The question writes nothing: no answer to it leaves anything unconfirmed.
  it.each([
    ["a thrown current", () => Promise.reject(new Error("lost"))],
    ["a lost current", async () => unknown as never],
  ])("takes %s as a plain refusal", async (_name, answer) => {
    const go = preparedBridge();
    go.current.mockImplementation(answer);
    expect(await calls.current(make(go).tasks)).toEqual(refused);
    expect(go.current).toHaveBeenCalledTimes(1);
  });

  it.each(["prepare", "submit", "cancel"] as const)(
    "takes a thrown %s as unknown and sends it once",
    async (name) => {
      const go = preparedBridge();
      go[name].mockRejectedValue(new Error("lost"));
      expect(await calls[name](make(go).tasks)).toEqual(unknown);
      expect(go[name]).toHaveBeenCalledTimes(1);
    },
  );

  it.each(["prepare", "submit"] as const)(
    "sends no %s after Quit claimed",
    async (name) => {
      const go = preparedBridge();
      const { ledger, tasks } = make(go);
      ledger.stop();
      expect(await calls[name](tasks)).toEqual(refused);
      expect(go[name]).not.toHaveBeenCalled();
    },
  );

  it.each(["prepare", "submit"] as const)(
    "does not use a %s answered after Quit claimed",
    async (name) => {
      const go = preparedBridge();
      const { ledger, tasks } = make(go);
      const answer = go[name].getMockImplementation()!;
      go[name].mockImplementation((async (input: never) => {
        ledger.stop();
        return answer(input);
      }) as never);
      expect(await calls[name](tasks)).toEqual(unknown);
    },
  );

  it("keeps a refused permit a refusal after Quit claimed", async () => {
    const go = preparedBridge();
    const { ledger, tasks } = make(go);
    const verdict = done({ granted: false, drop: false, code: "X" });
    go.submit.mockImplementation(async () => {
      ledger.stop();
      return verdict;
    });
    expect(await calls.submit(tasks)).toEqual(verdict);
  });

  it("is waited for by Quit while it writes the ledger", async () => {
    let answer!: () => void;
    const go = preparedBridge();
    go.prepare.mockReturnValue(
      new Promise((resolve) => (answer = () => resolve(unknown as never))),
    );
    const { ledger, tasks } = make(go);
    const preparing = calls.prepare(tasks);
    const sealed = vi.fn();
    const sealing = ledger
      .seal(Date.now() + 5_000, Promise.resolve())
      .catch((error) => sealed(error.message));
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(sealed).not.toHaveBeenCalled();
    answer();
    await sealing;
    // An answer that was lost may have stored a record.
    expect(sealed).toHaveBeenCalledWith(FAILED);
    expect(await preparing).toEqual(unknown);
  });

  it.each([
    ["a copy stayed", done({ removed: false })],
    ["the answer was lost", unknown],
    ["Go refused", refused],
  ])("has Quit report that %s", async (_name, answer) => {
    const go = preparedBridge();
    go.cancel.mockResolvedValue(answer as never);
    const { cleanups, tasks } = make(go);
    expect(await tasks.cancel(operationId, true)).toEqual(answer);
    await expect(cleanups.settled()).rejects.toThrow();
  });

  it.each(["refused", "unknown"] as const)(
    "tells a %s discard apart from the removal that was done",
    async (discard) => {
      const go = preparedBridge();
      go.cancel.mockResolvedValue(
        done({ removed: true, discard, code: "CHATGPT_TASK_JOURNAL_FAILED" }),
      );
      const { cleanups, tasks, ledger } = make(go);
      expect(await tasks.cancel(operationId, false)).toEqual({
        status: discard,
        code: FAILED,
      });
      // No copy stayed: Quit has no clean-up to report.
      await cleanups.settled();
      const sealed = ledger.seal(Date.now() + 1_000, Promise.resolve());
      // A record that may be written is what the ledger reports.
      if (discard === "unknown") await expect(sealed).rejects.toThrow(FAILED);
      else await sealed;
    },
  );

  it("asks the copies away after the ledger took its last command", async () => {
    const go = preparedBridge();
    const { ledger, cleanups, tasks } = make(go);
    await ledger.seal(Date.now() + 1_000, Promise.resolve());
    expect(await tasks.cancel(operationId, false)).toEqual(
      done({ removed: true }),
    );
    expect(go.cancel).toHaveBeenCalledExactlyOnceWith(operationId, true);
    await cleanups.settled();
  });

  it("asks a removal for Quit that Quit then waits for", async () => {
    let answer!: () => void;
    const go = preparedBridge();
    go.cancel.mockReturnValue(
      new Promise(
        (resolve) => (answer = () => resolve(done({ removed: true }))),
      ),
    );
    const { ledger, cleanups, tasks } = make(go);
    ledger.stop();
    tasks.drop(operationId);
    const settled = vi.fn();
    const settling = cleanups.settled().then(settled);
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(settled).not.toHaveBeenCalled();
    answer();
    await settling;
    expect(go.cancel).toHaveBeenCalledExactlyOnceWith(operationId, true);
  });

  // A preview Go holds that the desktop names no more is Go's to give up.
  it.each(["current", "prepare"] as const)(
    "names the preview still shown in a %s",
    async (name) => {
      const go = preparedBridge();
      let shown: string | undefined = "shown";
      const tasks = createPreparedTasks(
        () => go,
        createOperationLedger(() => null),
        createCleanups(),
        () => shown,
      );
      await calls[name](tasks);
      expect(go[name].mock.lastCall![0]).toMatchObject({ shownId: "shown" });
      shown = undefined;
      await calls[name](tasks);
      expect(go[name].mock.lastCall![0]).not.toHaveProperty("shownId");
    },
  );

  it("counts no write for a read-only task", async () => {
    const go = preparedBridge();
    go.prepare.mockResolvedValue(unknown as never);
    go.cancel.mockRejectedValue(new Error("lost"));
    const { ledger, cleanups, tasks } = make(go);
    await tasks.prepare({ ...command, kind: "readonly" } as never);
    await tasks.forget(operationId);
    expect(go.cancel).toHaveBeenCalledExactlyOnceWith(operationId, true);
    await cleanups.settled();
    await ledger.seal(Date.now() + 1_000, Promise.resolve());
  });

  it("asks Go to clean up once and lets Quit wait for it", async () => {
    let answer!: () => void;
    const go = preparedBridge();
    go.recover.mockReturnValue(
      new Promise((resolve) => (answer = () => resolve(done({})))),
    );
    const { cleanups, tasks } = make(go);
    const recovering = tasks.recover();
    const settled = vi.fn();
    const settling = cleanups.settled().then(settled);
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(settled).not.toHaveBeenCalled();
    answer();
    await recovering;
    await settling;
    expect(go.recover).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["Go could not remove a copy", refused],
    ["the answer was lost", unknown],
  ])("has Quit report that at the start %s", async (_name, answer) => {
    const go = preparedBridge();
    go.recover.mockResolvedValue(answer as never);
    const { cleanups, tasks } = make(go);
    await tasks.recover();
    await expect(cleanups.settled()).rejects.toThrow();
  });

  it("has nothing to clean up without a Go core", async () => {
    const { cleanups, tasks } = make(null);
    await tasks.recover();
    await cleanups.settled();
  });

  it("passes a verdict through", async () => {
    expect(await calls.current(make(preparedBridge()).tasks)).toEqual(
      done(stands),
    );
  });

  it.each([
    ["CHATGPT_ATTACHMENT_TOO_LARGE", "refused", "CHATGPT_ATTACHMENT_TOO_LARGE"],
    [
      "CHATGPT_ATTACHMENT_TOO_LARGE",
      "unknown",
      "CHATGPT_CONVERSATION_UNCONFIRMED",
    ],
    [
      "CHATGPT_TASK_PROMOTION_PENDING",
      "refused",
      "CHATGPT_TASK_PROMOTION_PENDING",
    ],
    ["CHATGPT_TASK_JOURNAL_TRANSITION", "refused", FAILED],
  ] as const)("tells %s %s as %s", (code, status, told) => {
    expect(taskFailure({ status, code })).toBe(told);
  });

  it("tells a code Go did not name as a ledger failure", () => {
    expect(taskReason("SOMETHING_ELSE")).toBe(FAILED);
    expect(taskReason("CHATGPT_TASK_PREVIEW_EXPIRED")).toBe(
      "CHATGPT_TASK_PREVIEW_EXPIRED",
    );
  });
});
