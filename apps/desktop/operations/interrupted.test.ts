import { expect, it, vi } from "vitest";
import {
  answered,
  fakeOperationsLog,
} from "../../../tests/support/operations-log";
import { RequestNotSentError } from "../engine/bridge/errors";
import { noticeInterruptedCommand } from "./interrupted";
import { OperationsStore } from "./store";

// An in-memory log and a status-port double; no process, provider or recovery.
// That the notice is written once, and only over a whole read, is the log
// owner's rule (apps/engine/modules/computer, `audit` packages).

function ports(
  interrupted: () => Promise<boolean>,
  archived: () => Promise<boolean> = async () => false,
) {
  const noticeInterrupted = vi.fn(async () => undefined);
  const warn = vi.fn();
  return {
    noticeInterrupted,
    warn,
    run: () =>
      noticeInterruptedCommand({
        core: () => ({ interruptedCommand: interrupted }),
        operationsStore: () => ({ noticeInterrupted }),
        archivedShell: archived,
        warn,
      }),
  };
}

it.each([
  [false, false, 0],
  [true, false, 1],
  [false, true, 1],
])(
  "asks for the notice only of a command left under way: %s %s",
  async (current, archived, asked) => {
    const f = ports(
      async () => current,
      async () => archived,
    );
    await f.run();
    expect(f.noticeInterrupted).toHaveBeenCalledTimes(asked);
    expect(f.warn).not.toHaveBeenCalled();
  },
);

const gone = async (): Promise<boolean> => {
  throw Error("gone");
};

it.each([
  ["core", gone, undefined],
  ["lifecycle", async () => true, gone],
])(
  "only warns when the command cannot be observed: %s",
  async (_, current, archived) => {
    const f = ports(current, archived);
    await f.run();
    expect(f.warn).toHaveBeenCalledWith(
      "The interrupted command notice is unavailable.",
    );
    expect(f.noticeInterrupted).not.toHaveBeenCalled();
  },
);

it("only warns where there is no core", async () => {
  const warn = vi.fn();
  const noticeInterrupted = vi.fn(async () => undefined);
  await noticeInterruptedCommand({
    core: () => null,
    operationsStore: () => ({ noticeInterrupted }),
    archivedShell: async () => false,
    warn,
  });
  expect(warn).toHaveBeenCalledOnce();
  expect(noticeInterrupted).not.toHaveBeenCalled();
});

it("asks the log owner once, again only while the request was not taken", async () => {
  const log = fakeOperationsLog();
  let refusals = 1;
  log.intercept = (method) => {
    if (method !== "operation.log.interrupted") return undefined;
    if (refusals-- > 0) return Promise.reject(new RequestNotSentError());
    return Promise.resolve(answered({ recorded: true }));
  };
  await new OperationsStore(() => log.link).noticeInterrupted();
  expect(log.calls).toEqual([
    { method: "operation.log.interrupted", body: {} },
    { method: "operation.log.interrupted", body: {} },
  ]);
});

it("never asks again after an answer that was lost, nor without a core", async () => {
  const log = fakeOperationsLog();
  log.intercept = () => Promise.reject(Error("lost"));
  await new OperationsStore(() => log.link).noticeInterrupted();
  expect(log.calls).toHaveLength(1);
  await new OperationsStore(() => null).noticeInterrupted();
  expect(log.calls).toHaveLength(1);
});
