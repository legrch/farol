import { describe, expect, it } from "vitest";
import { fakeOperationsLog } from "../../../tests/support/operations-log";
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

  it("passes the log's delta to a window that holds what it builds on", async () => {
    const log = fakeOperationsLog();
    const store = new OperationsStore(() => log.link);
    const record = async () => {
      store.record(
        { source: "You", kind: "chat.turn", target: {} },
        "done",
        null,
        0,
      );
      await store.flush(5000);
    };
    // A delta of fewer parts than rows: two rows stand.
    await record();
    await record();
    const first = await store.view("", 5000);
    expect((first as unknown as { entries: unknown[] }).entries).toHaveLength(
      2,
    );
    const held = (first as { revision: string }).revision;
    const same = await store.view(held, 5000);
    expect(same).toMatchObject({ revision: held });
    expect(same).not.toHaveProperty("entries");
    expect(same).not.toHaveProperty("delta");

    await record();
    const next = await store.view(held, 5000);
    expect(next).toMatchObject({
      since: held,
      delta: [[0, 2], { kind: "chat.turn" }],
    });
    expect(next).not.toHaveProperty("entries");
    // A window that holds anything else is told every row.
    const other = await store.view("another", 5000);
    expect((other as unknown as { entries: unknown[] }).entries).toHaveLength(
      3,
    );
    // A row that cannot be read keeps its place and is counted.
    log.entries.push({ ...log.entries[0]!, id: "not an id", at: Date.now() });
    const spoilt = await store.view("", 5000);
    expect((spoilt as unknown as { entries: unknown[] }).entries[3]).toBeNull();
    expect(spoilt.corruptLines).toBe(1);
    expect((await store.snapshot(5000)).entries).toHaveLength(3);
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
