import { describe, expect, it } from "vitest";
import type { ActivityEntry } from "./entry";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  activityGroupResult,
  activityGroups,
  activityItems,
  activityPhase,
  activityResult,
  activitySearchText,
  activitySelection,
  activityTitle,
  eventState,
} from "./model";

const done: ActivityEntry = {
  id: "one",
  at: 1,
  source: "You",
  kind: "workspace.add",
  label: "workspace add",
  outcome: "done",
  target: { workspace: "Docs" },
  operation: "Docs",
  phase: "done",
  code: null,
  durationMs: 12,
  taskId: "",
  turnId: "",
  generation: 0,
};

type Row = WindowSnapshot["activity"][number];
const row = (over: Partial<Row>): Row =>
  ({
    id: "e1",
    label: "Event one",
    kind: "turn.terminal",
    phase: "completed",
    at: Date.UTC(2026, 0, 2, 3, 4, 5),
    taskId: "t1",
    turnId: "u1",
    generation: 1,
    ...over,
  }) as unknown as Row;
function snap(
  activity: Row[],
  over: Record<string, unknown> = {},
  destination: Record<string, unknown> = {},
) {
  return {
    status: "current",
    runtime: "ready",
    overlay: "none",
    sidebar: "expanded",
    activity,
    tasks: { tasks: [{ taskId: "t1", turnId: "u1", label: "Chat" }] },
    destination: { area: "activity", ...destination },
    ...over,
  } as unknown as WindowSnapshot;
}

describe("activity selection", () => {
  const rows = [
    row({ id: "a", label: "A", phase: "completed" }),
    row({ id: "b", label: "B", phase: "outcome_unknown" }),
  ];
  it("lists newest first and filters to events needing attention", () => {
    const s = snap(rows);
    expect(activityItems(s, "all").map((r) => r.id)).toEqual(["b", "a"]);
    expect(activityItems(s, "attention").map((r) => r.id)).toEqual(["b"]);
  });
  it("selects the first item when none is addressed", () => {
    const sel = activitySelection(snap(rows), "all");
    expect(sel.selected?.id).toBe("b");
    expect(sel.missing).toBe(false);
    expect(sel.filtered).toBe(false);
  });
  it("reports a missing addressed event and a filtered-out one", () => {
    expect(
      activitySelection(snap(rows, {}, { activityId: "zzz" }), "all").missing,
    ).toBe(true);
    const out = activitySelection(
      snap(rows, {}, { activityId: "a" }),
      "attention",
    );
    expect(out.filtered).toBe(true);
    expect(out.missing).toBe(false);
  });
  it("titles the page from the selected event unless filtered or diagnostic", () => {
    expect(activityTitle(snap(rows), "all")).toBe("B");
    expect(
      activityTitle(snap(rows, {}, { activityId: "a" }), "attention"),
    ).toBe("Activity");
    expect(activityTitle(snap(rows, { activityDiagnostics: {} }), "all")).toBe(
      "Activity",
    );
  });
  it("words the phase", () => {
    expect(activityPhase(row({ phase: "outcome_unknown" }))).toBe(
      "outcome unknown",
    );
    expect(activityPhase(row({ phase: null }))).toBe("Phase not recorded");
  });
});

it("does not turn an unknown process start into success after a later exit observation", () => {
  const start: ActivityEntry = {
    ...done,
    kind: "computer_shell_start",
    outcome: "unknown",
  };
  const terminal: ActivityEntry = {
    ...done,
    kind: "computer.process.terminal",
    exit: { kind: "code", value: 0 },
  };
  expect(activityGroupResult([terminal, start])).toMatchObject({
    outcome: "unknown",
    issue: true,
    text: "Exit 0 · result unconfirmed",
  });
});
it.each(["pending", "refused", "failed"] as const)(
  "does not present a process group as done when a related request is %s",
  (outcome) => {
    const start: ActivityEntry = {
      ...done,
      kind: "computer_shell_start",
    };
    const terminal: ActivityEntry = {
      ...done,
      kind: "computer.process.terminal",
      exit: { kind: "code", value: 0 },
    };
    const request: ActivityEntry = {
      ...done,
      kind: "computer_shell_cancel",
      outcome,
    };
    expect(activityGroupResult([terminal, start, request])).toMatchObject({
      outcome,
      issue: outcome !== "pending",
      text: `Exit 0 · request ${outcome}`,
    });
  },
);
it("preserves a failed terminal result when another request is pending", () => {
  const terminal: ActivityEntry = {
    ...done,
    kind: "computer.process.terminal",
    exit: { kind: "code", value: 126 },
  };
  const request: ActivityEntry = {
    ...done,
    kind: "computer_shell_cancel",
    outcome: "pending",
  };
  expect(activityGroupResult([terminal, request])).toMatchObject({
    outcome: "failed",
    issue: true,
    text: "Exit 126",
  });
});
it("labels a send acknowledgement without presenting a completed test", () => {
  expect(
    activityResult({
      ...done,
      kind: "chatgpt.run-connection-test",
      code: "CHATGPT_SEND_REQUESTED",
    }).text,
  ).toBe("Send requested");
});
it("finds a row by the name it is shown under", () => {
  expect(
    activitySearchText({
      ...done,
      kind: "computer_shell_start",
      label: "Interrupted command: outcome unknown",
    }),
  ).toContain("interrupted command");
});

it.each([
  ["completed", "Done"],
  ["done", "Done"],
  ["outcome_unknown", "Result unconfirmed"],
  ["running", "Working"],
  ["pending", "Pending"],
  ["refused", "Refused"],
  ["failed", "Failed"],
  ["cancelled", "Interrupted"],
  ["observed", "Recorded"],
  [null, "Recorded"],
])("calls the state %s %s", (phase, word) => {
  expect(eventState(phase)).toBe(word);
});

it("keeps a refused repeat by another client out of a successful command", () => {
  const ref = {
    owner: "computer.process" as const,
    operationId: "shared",
    buildId: "build",
    runtimeId: "runtime",
    binding: "accepted" as const,
  };
  const start: ActivityEntry = {
    ...done,
    source: "ChatGPT",
    kind: "computer_shell_start",
    operationRef: ref,
  };
  const end: ActivityEntry = {
    ...start,
    id: "end",
    kind: "computer.process.terminal",
    exit: { kind: "code", value: 0 },
  };
  const repeat: ActivityEntry = {
    ...start,
    id: "repeat",
    source: "Claude",
    outcome: "refused",
  };
  const read: ActivityEntry = {
    ...repeat,
    id: "read",
    kind: "computer_shell_read",
    subjectRef: ref,
  };
  const groups = activityGroups([read, repeat, end, start]);
  expect(groups).toEqual([
    [read, repeat],
    [end, start],
  ]);
  expect(activityGroupResult(groups[1]!)).toMatchObject({ outcome: "done" });
});
