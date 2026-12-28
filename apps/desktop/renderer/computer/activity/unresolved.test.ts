import { expect, it } from "vitest";
import { initial } from "../../window/snapshot";
import type { ActivityEntry } from "./entry";
import { activityRows } from "./unresolved";

const entry = (id: string, change: Partial<ActivityEntry>): ActivityEntry => ({
  id,
  taskId: "",
  turnId: "",
  generation: 1,
  label: "Read a file",
  kind: "computer_read",
  source: "ChatGPT",
  outcome: "unknown",
  at: 1,
  phase: null,
  operation: null,
  code: null,
  ...change,
});
const rows = (...activity: ActivityEntry[]) =>
  activityRows({ ...initial, activity });

it("lists what was recorded without an outcome", () => {
  expect(rows(entry("read", {}), entry("done", { outcome: "done" }))).toEqual([
    {
      id: "operation:read",
      label: "ChatGPT: Read a file",
      state: "unknown",
      at: 1,
      inProgress: false,
      code: null,
      cause:
        "This is the recorded outcome of an earlier operation. Inspect its original result; do not submit it again.",
    },
  ]);
});

it("tells an interrupted command and one that still runs", () => {
  const causes = rows(
    entry("cut", { code: "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN" }),
    entry("runs", { outcome: "pending", inFlight: true }),
  ).map((row) => row.cause);
  expect(causes[0]).toContain("An earlier command was interrupted.");
  expect(causes[1]).toBe("This action is still running. Wait for its result.");
});

it("leaves out records that name nothing left to settle", () => {
  expect(
    rows(
      entry("look", { kind: "chatgpt.observe-sign-in" }),
      entry("file", { kind: "support.export" }),
    ),
  ).toEqual([]);
});
