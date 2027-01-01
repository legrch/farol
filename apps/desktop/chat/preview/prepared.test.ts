import { describe, expect, it, vi } from "vitest";
import {
  done,
  preparedBridge,
  stands,
} from "../../../../tests/support/prepared";
import { createCleanups } from "../../host/quit/cleanups";
import { createPreparedTasks, taskFailure, taskReason } from "./prepared";

const FAILED = "CHATGPT_TASK_JOURNAL_FAILED";
const query = { kind: "readonly", facts: { buildId: "b" } } as const;
const refused = { status: "refused", code: FAILED } as const;
const unknown = { status: "unknown", code: FAILED } as const;

function make(go: ReturnType<typeof preparedBridge> | null) {
  const cleanups = createCleanups();
  return { cleanups, tasks: createPreparedTasks(() => go, cleanups) };
}

describe("the desktop's side of the prepared task", () => {
  it("refuses a question without a Go core", async () => {
    expect(await make(null).tasks.current(query)).toEqual(refused);
  });

  // The question writes nothing: no answer to it leaves anything unconfirmed.
  it.each([
    ["a thrown current", () => Promise.reject(new Error("lost"))],
    ["a lost current", async () => unknown as never],
  ])("takes %s as a plain refusal", async (_name, answer) => {
    const go = preparedBridge();
    go.current.mockImplementation(answer);
    expect(await make(go).tasks.current(query)).toEqual(refused);
    expect(go.current).toHaveBeenCalledTimes(1);
  });

  // A preview Go holds that the desktop names no more is Go's to give up.
  it("names the preview still shown", async () => {
    const go = preparedBridge();
    let shown: string | undefined = "shown";
    const tasks = createPreparedTasks(
      () => go,
      createCleanups(),
      () => shown,
    );
    await tasks.current(query);
    expect(go.current).toHaveBeenLastCalledWith({ ...query, shownId: "shown" });
    shown = undefined;
    await tasks.current(query);
    expect(go.current).toHaveBeenLastCalledWith(query);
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
    expect(await make(preparedBridge()).tasks.current(query)).toEqual(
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
