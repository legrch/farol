import { afterEach, expect, it, vi } from "vitest";
import { OperationsSnapshotSchema } from "../../../apps/desktop/renderer/operations-contract";
import { journalReader } from "./journal";

afterEach(() => vi.restoreAllMocks());

const id = (n: number) =>
  `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const entry = (n: number, outcome = "done") => ({
  id: id(n),
  at: 1_700_000_000_000 + n,
  source: "ChatGPT",
  kind: "computer_workspace_read",
  target: { workspace: "Project", relativePath: `file-${n}` },
  outcome,
  code: null,
  durationMs: 1,
});
const reply = (entries: readonly unknown[], more: object = {}) => ({
  entries,
  corruptLines: 0,
  writeFailures: 0,
  ...more,
});
// Each reply arrives from the main process as a copy of its own.
const sent = <T>(value: T): T => structuredClone(value);
/** How many entries each check of a reply was given. */
function checked() {
  const parse = vi.spyOn(OperationsSnapshotSchema, "parse");
  return () =>
    parse.mock.calls.map(
      ([value]) => (value as { entries: [] }).entries.length,
    );
}
const full = Array.from({ length: 20_000 }, (_, n) => entry(n));

it("does nothing with a full log that repeats the last one", () => {
  const journal = journalReader();
  expect(journal.read(sent(reply(full)))?.activity).toHaveLength(20_000);
  const given = checked();
  expect(journal.read(sent(reply(full)))).toBeNull();
  expect(journal.read(sent(reply(full)))).toBeNull();
  expect(given()).toEqual([]);
});

it("checks and replaces only the rows that changed", () => {
  const journal = journalReader();
  const before = journal.read(sent(reply(full)))!.activity!;
  const given = checked();
  const entries = [...full.slice(0, 19_999), entry(19_999, "failed")];
  const after = journal.read(sent(reply(entries)));
  expect(after).not.toBeNull();
  expect(given()).toEqual([1]);
  const rows = after!.activity!;
  expect(rows[19_999]!.outcome).toBe("failed");
  expect(rows.filter((row, n) => row !== before[n])).toHaveLength(1);
});

it("keeps the list itself when only what surrounds it changed", () => {
  const journal = journalReader();
  const first = journal.read(sent(reply(full.slice(0, 3))))!;
  const given = checked();
  const next = journal.read(
    sent(reply(full.slice(0, 3), { writeFailures: 1 })),
  )!;
  expect(next.activity).toBe(first.activity);
  expect(next.activityDiagnostics?.writeFailures).toBe(1);
  expect(given()).toEqual([0]);
});

it("marks and unmarks an operation under way without checking it again", () => {
  const journal = journalReader();
  const lifecycle = { id: id(7), phase: "started" };
  const entries = [{ ...entry(1, "pending"), lifecycle }, entry(2)];
  const idle = journal.read(sent(reply(entries)))!.activity!;
  const given = checked();
  const running = journal.read(
    sent(reply(entries, { activeLifecycleIds: [id(7)] })),
  )!.activity!;
  expect(running[0]!.inFlight).toBe(true);
  expect(running[1]).toBe(idle[1]);
  const over = journal.read(sent(reply(entries)))!.activity!;
  expect("inFlight" in over[0]!).toBe(false);
  expect(given()).toEqual([0, 0]);
});

it("drops the rows the log dropped", () => {
  const journal = journalReader();
  const before = journal.read(sent(reply(full.slice(0, 3))))!.activity!;
  const after = journal.read(sent(reply(full.slice(1, 3))))!.activity!;
  expect(after).toHaveLength(2);
  expect(after[0]).toBe(before[1]);
});

it("says a failure once, and publishes the same log again after it", () => {
  const journal = journalReader();
  const first = journal.read(sent(reply(full.slice(0, 3))))!;
  expect(journal.fail()?.activityDiagnostics?.writeFailures).toBe(1);
  expect(journal.fail()).toBeNull();
  const again = journal.read(sent(reply(full.slice(0, 3))))!;
  expect(again.activity).toBe(first.activity);
  expect(again.activityDiagnostics).toEqual(first.activityDiagnostics);
});

it("refuses a reply that is not a log it can take", () => {
  const journal = journalReader();
  expect(() => journal.read(undefined)).toThrow();
  expect(() => journal.read({ entries: "no" })).toThrow();
  expect(() => journal.read(reply([{ id: id(1) }]))).toThrow();
  expect(() => journal.read(reply([...full, entry(20_000)]))).toThrow();
  expect(journal.read(reply(full.slice(0, 1)))?.activity).toHaveLength(1);
});

it("asks from the revision it published and takes no log for unchanged", () => {
  const journal = journalReader();
  expect(journal.known()).toBe("");
  const first = sent(reply(full, { revision: "r:1" }));
  expect(journal.read(first)?.activity).toHaveLength(20_000);
  expect(journal.known()).toBe("r:1");
  const given = checked();
  expect(journal.read({ unchanged: true, revision: "r:1" })).toBeNull();
  expect(journal.known()).toBe("r:1");
  // The same log under a new name is held under that name.
  expect(journal.read(sent(reply(full, { revision: "r:2" })))).toBeNull();
  expect(journal.known()).toBe("r:2");
  expect(given()).toEqual([]);
});

it("asks for everything after a lost or a strange answer", () => {
  const journal = journalReader();
  journal.read(sent(reply(full, { revision: "r:1" })));
  journal.fail();
  expect(journal.known()).toBe("");
  const again = journal.read(sent(reply(full, { revision: "r:1" })));
  expect(again?.activity).toHaveLength(20_000);
  expect(journal.read({ unchanged: true, revision: "r:9" })).toBeNull();
  expect(journal.known()).toBe("");
});

it("builds the log from the rows it holds and the rows it is sent", () => {
  const journal = journalReader();
  const before = journal.read(sent(reply(full, { revision: "r:1" })))!;
  const given = checked();
  const after = journal.read({
    ...sent(reply([])),
    entries: undefined,
    revision: "r:2",
    since: "r:1",
    // The oldest row is gone, one is written again and one is new.
    delta: [[1, 9999], entry(10_000, "failed"), [10_001, 9999], entry(20_000)],
  })!;
  expect(journal.known()).toBe("r:2");
  expect(given()).toEqual([2]);
  const rows = after.activity!;
  expect(rows).toHaveLength(20_000);
  expect(rows[0]).toBe(before.activity![1]);
  expect(rows[9999]!.outcome).toBe("failed");
  expect(rows[19_999]!.id).toBe(id(20_000));
});

it("asks for everything when the delta builds on rows it does not hold", () => {
  const journal = journalReader();
  const delta = { entries: undefined, delta: [[0, 1]], revision: "r:3" };
  // Nothing is held yet.
  expect(journal.read({ ...reply([]), ...delta, since: "" })).toBeNull();
  journal.read(sent(reply(full, { revision: "r:1" })));
  expect(journal.read({ ...reply([]), ...delta, since: "r:2" })).toBeNull();
  expect(journal.known()).toBe("");
});
