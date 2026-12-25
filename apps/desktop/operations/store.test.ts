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

  it("counts rows as resolved only under the names the log says it used", async () => {
    const log = fakeOperationsLog();
    const store = new OperationsStore(() => log.link);
    const names = (...ids: string[]) =>
      ids.map((workspaceId) => ({ workspaceId, label: `Name ${workspaceId}` }));
    const record = (workspace: string) =>
      store.record(
        {
          source: "You",
          kind: "chat.turn",
          target: { workspace, relativePath: `${workspace}.txt` },
        },
        "done",
        null,
        0,
      );
    type View = {
      revision: string;
      entries?: { target: Record<string, unknown> }[];
    };
    const view = async (known: string, deadline = 5000) =>
      (await store.view(known, deadline)) as unknown as View;

    store.setWorkspaceLabels(names("w1"));
    record("w1");
    await store.flush(5000);
    // The log takes the next names, under which it resolves, but cannot save
    // them.
    log.intercept = (method, body) =>
      method === "operation.log.labels"
        ? Promise.resolve(
            answered({
              ...(log.take(method, body) as { data: object }).data,
              saved: false,
            }),
          )
        : undefined;
    store.setWorkspaceLabels(names("w1", "w2"));
    record("w2");
    await store.flush(5000);
    const told = await view("");
    expect(told.entries![1]!.target).toMatchObject({
      workspace: "Name w2",
      relativePath: "w2.txt",
    });
    // Unsaved names are still the log's: an unchanged read sends no rows.
    expect(await view(told.revision)).not.toHaveProperty("entries");

    // A workspace is removed, and the read stalls before the log answers.
    let release!: () => void;
    const stalled = new Promise<void>((done) => (release = done));
    log.intercept = (method, body) =>
      method === "operation.log.snapshot"
        ? stalled.then(() => log.take(method, body))
        : undefined;
    store.setWorkspaceLabels(names("w1"));
    const fallback = await view(told.revision, 10);
    expect(fallback.entries!.map((entry) => entry.target)).toEqual([
      expect.objectContaining({
        workspace: "Name w1",
        relativePath: "w1.txt",
      }),
      { workspace: "[unknown workspace]" },
    ]);
    // Rows resolved here are named, and the same ones are not sent again.
    expect(fallback.revision).not.toBe(told.revision);
    expect(await view(fallback.revision, 10)).not.toHaveProperty("entries");
    release();
    log.intercept = undefined;
    const after = await view(fallback.revision);
    expect(after.entries![1]!.target).toEqual({
      workspace: "[unknown workspace]",
    });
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
