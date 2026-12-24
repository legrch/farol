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
