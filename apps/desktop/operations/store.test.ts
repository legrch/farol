import { describe, expect, it } from "vitest";
import {
  answered,
  fakeOperationsLog,
} from "../../../tests/support/operations-log";
import { OperationsStore } from "./store";

// An in-memory log; the rules of a row belong to the Go log owner.
const metadata = { source: "You", kind: "chat.turn", target: {} } as const;

describe("operations store", () => {
  it("sends what was recorded, in order, before shutdown returns", async () => {
    const log = fakeOperationsLog();
    const store = new OperationsStore(() => log.link);
    store.record(metadata, "unknown", null, 1);
    store.record(
      { ...metadata, kind: "model.responses.turn" },
      "unknown",
      null,
      2,
    );
    await expect(store.shutdown(5000)).resolves.toBe(true);
    expect(log.entries.map((entry) => entry.kind)).toEqual([
      "chat.turn",
      "model.responses.turn",
    ]);
  });

  it("keeps the rows the log sends again as they were", async () => {
    const row = (n: number, outcome = "done") => ({
      id: `00000000-0000-4000-8000-00000000000${n}`,
      at: n,
      source: "You",
      kind: "chat.turn",
      target: {},
      outcome,
      code: null,
      durationMs: 0,
    });
    let entries = [row(1), row(2, "pending")];
    let revision = "r1";
    const log = fakeOperationsLog();
    log.intercept = (method, body) =>
      method !== "operation.log.snapshot"
        ? undefined
        : Promise.resolve(
            answered({
              revision,
              unchanged: body.known === revision,
              // As from the pipe: every answer is new objects.
              entries: body.known === revision ? [] : structuredClone(entries),
              diagnostics: { writeFailures: 0 },
              corruptLines: 0,
              readIncomplete: false,
            }),
          );
    const store = new OperationsStore(() => log.link);
    const labels = [{ workspaceId: "w1", label: "Project" }];
    store.setWorkspaceLabels(labels);
    const first = (await store.snapshot(5000)).entries;
    // The same names told again change nothing.
    store.setWorkspaceLabels(structuredClone(labels));
    const same = (await store.snapshot(5000)).entries;
    expect(same[0]).toBe(first[0]);
    expect(same[1]).toBe(first[1]);

    entries = [row(1), row(2), row(3)];
    revision = "r2";
    const changed = (await store.snapshot(5000)).entries;
    expect(changed).toEqual(entries);
    expect(changed[0]).toBe(first[0]);
    expect(changed[1]).not.toBe(first[1]);
  });

  it("never sends again a batch whose answer was lost", async () => {
    const log = fakeOperationsLog();
    log.intercept = () => Promise.reject(Error("lost"));
    const store = new OperationsStore(() => log.link);
    store.record(metadata, "unknown", null, 1);
    await store.shutdown(5000);
    const appends = log.calls.filter((call) =>
      JSON.stringify(call.body).includes("chat.turn"),
    );
    expect(appends).toHaveLength(1);
  });
});
