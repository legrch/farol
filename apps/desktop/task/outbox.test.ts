import { describe, expect, it } from "vitest";
import { createOutbox, type Report } from "./outbox";

const task = { taskId: "a", turnId: "turn" };
const idle = { kind: "activity", task, fact: { activity: "idle" } } as const;
const running = {
  kind: "activity",
  task,
  fact: { activity: "running" },
} as const;
const unknown = {
  kind: "activity",
  task,
  fact: { activity: "outcome_unknown" },
} as const;
const opened = { kind: "window", task, fact: { window: "opened" } } as const;
const failed = { kind: "window", task, fact: { window: "failed" } } as const;
const address = {
  kind: "conversation",
  task,
  fact: { conversation: "https://chatgpt.com/c/one" },
} as const;
const cleared = {
  kind: "conversation",
  task,
  fact: { conversation: null },
} as const;
const cancel = {
  kind: "cancelled",
  task,
  ticket: "one",
  result: "cancelled",
} as const;
const second = { ...cancel, ticket: "two" };

function drain(box: ReturnType<typeof createOutbox>) {
  const reports: Report[] = [];
  for (let item = box.first("a"); item; item = box.first("a")) {
    reports.push(item.report);
    box.remove("a", item);
  }
  return reports;
}

describe("reports still owed", () => {
  it.each([
    [
      [idle, running, idle, idle],
      [running, idle],
    ],
    [[running, idle, unknown], [unknown]],
    [
      [opened, failed, opened, opened],
      [failed, opened],
    ],
    [[failed, opened, failed], [failed]],
    [
      [idle, opened, cancel, running, failed],
      [idle, opened, cancel, running, failed],
    ],
    [
      [address, cancel, idle, second, cleared],
      [cancel, idle, second, cleared],
    ],
    [
      [idle, cancel, idle, second, idle, running],
      [idle, cancel, idle, second, running],
    ],
  ] as const)("coalesces %j in order", (reports, expected) => {
    const box = createOutbox();
    for (const report of reports) box.owe("a", report, false);
    expect(box.shownSteps).toBe(1);
    expect(drain(box)).toEqual(expected);
    expect(box.shownSteps).toBe(2);
    expect(box.empty).toBe(true);
  });

  it.each([true, false])(
    "keeps the Quit obligation when the first address was late=%s",
    (late) => {
      const box = createOutbox();
      box.owe("a", address, late);
      const sending = box.first("a")!;
      box.owe("a", cleared, true);
      box.remove("a", sending);
      expect(box.dueAtQuit).toBe(!late);
      expect(drain(box)).toEqual([cleared]);
    },
  );

  it.each([
    ["idle", [address]],
    ["outcome_unknown", [address]],
    [null, []],
  ] as const)("takes over a task with lifecycle %s", (lifecycle, expected) => {
    const box = createOutbox();
    for (const report of [running, cancel, failed, address])
      box.owe("a", report, false);
    box.handedOver(true);
    expect(box.cancellations()).toEqual([]);
    box.lose("b");
    box.takeOver(new Map(lifecycle === null ? [] : [["a", lifecycle]]), 3, 10);
    expect(box.shownSteps).toBe(8);
    expect(box.lost("a")).toBe(false);
    expect(box.doubted("b")).toBe(false);
    expect(drain(box)).toEqual(expected);
    expect(box.empty).toBe(true);
  });

  it("never queues a lost answer and forgets the doubt on close", () => {
    const box = createOutbox();
    box.owe("a", cancel, false);
    box.lose("a");
    expect(drain(box)).toEqual([cancel]);
    expect(box.tasks()).toEqual([]);
    expect(box.doubted("a")).toBe(true);
    expect(box.shownSteps).toBe(1);
    box.owe("a", address, false);
    box.close("a");
    expect(box.empty).toBe(true);
    expect(box.doubted("a")).toBe(false);
    expect(box.shownSteps).toBe(2);
  });
});
