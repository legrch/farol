import { expect, it } from "vitest";
import {
  answered,
  fakeOperationsLog,
} from "../../../tests/support/operations-log";
import type { Outcome } from "../engine/bridge/wire";
import { OperationsWriter } from "./writer";

const metadata = { source: "You", kind: "chat.turn", target: {} } as const;

it("counts a lost answer without replaying the accepted batch", async () => {
  const log = fakeOperationsLog();
  const writer = new OperationsWriter(() => log.link, Date.now, 16, 4096, 250);
  log.intercept = (method, body) => {
    if (method !== "operation.log.append" || !body.entries.length)
      return undefined;
    log.take(method, body);
    return Promise.reject(Error("answer lost"));
  };
  writer.buffer.record(metadata, "unknown", null, 1);
  await expect(writer.flush(5000)).resolves.toBe(false);
  await expect(writer.shutdown(5000)).resolves.toBe(true);
  expect(log.sent()).toHaveLength(1);
  expect(log.entries).toHaveLength(1);
  expect(writer.buffer.own().counters).toMatchObject({
    writeFailures: 1,
    droppedEntries: 1,
    unrecordedUncertainEntries: 1,
  });
});

it.each(["refused", "unknown", "invalid"])(
  "fails a flush without replaying an entry answered %s",
  async (word) => {
    const log = fakeOperationsLog();
    const writer = new OperationsWriter(
      () => log.link,
      Date.now,
      16,
      4096,
      250,
    );
    log.intercept = (method, body) =>
      method === "operation.log.append" && body.entries.length
        ? Promise.resolve(answered({ entries: ["kept", word], saved: true }))
        : undefined;
    writer.buffer.record(metadata, "done", null, 1);
    writer.buffer.record(metadata, "unknown", null, 2);
    const flushed = await writer.flush(5000);
    await expect(writer.shutdown(5000)).resolves.toBe(true);
    expect(log.sent()).toHaveLength(2);
    expect(flushed).toBe(false);
  },
);

it("fails a flush whose refused entry was answered as the core went away", async () => {
  const log = fakeOperationsLog();
  let gone = false;
  const writer = new OperationsWriter(
    () => (gone ? null : log.link),
    Date.now,
    16,
    4096,
    250,
  );
  log.intercept = (method, body) => {
    if (method !== "operation.log.append" || !body.entries.length)
      return undefined;
    gone = true;
    return Promise.resolve(answered({ entries: ["refused"], saved: true }));
  };
  writer.buffer.record(metadata, "done", null, 1);
  await expect(writer.flush(5000)).resolves.toBe(false);
  gone = false;
  await expect(writer.shutdown(5000)).resolves.toBe(true);
  expect(log.sent()).toHaveLength(1);
});

it("requires a receipt for each entry before confirming an append", async () => {
  const log = fakeOperationsLog();
  const writer = new OperationsWriter(() => log.link, Date.now, 16, 4096, 250);
  log.intercept = (method, body) =>
    method === "operation.log.append" && body.entries.length
      ? Promise.resolve(answered({ entries: [], saved: true }))
      : undefined;
  writer.buffer.record(metadata, "unknown", null, 1);
  await expect(writer.shutdown(5000)).resolves.toBe(false);
  expect(log.sent()).toHaveLength(1);
  expect(writer.buffer.own().counters).toMatchObject({
    writeFailures: 1,
    droppedEntries: 1,
    unrecordedUncertainEntries: 1,
  });
});

it("requires a boolean confirmation from flush", async () => {
  const log = fakeOperationsLog();
  const writer = new OperationsWriter(() => log.link, Date.now, 16, 4096, 250);
  log.intercept = (method) =>
    method === "operation.log.flush"
      ? Promise.resolve(answered({ saved: "false", drained: true }))
      : undefined;
  await expect(writer.shutdown(5000)).resolves.toBe(false);
});

it("resends the original batch in order only after pre-handler backpressure", async () => {
  const log = fakeOperationsLog();
  const writer = new OperationsWriter(() => log.link, Date.now, 16, 4096, 250);
  log.intercept = (method) => {
    if (method !== "operation.log.append") return undefined;
    log.intercept = undefined;
    return Promise.resolve({
      status: "unavailable",
      code: "handler_backpressure",
    } as unknown as Outcome);
  };
  writer.buffer.record(metadata, "done", null, 1);
  writer.buffer.record(metadata, "unknown", null, 2);
  await expect(writer.shutdown(5000)).resolves.toBe(true);
  expect(log.entries.map((entry) => entry.durationMs)).toEqual([1, 2]);
  expect(log.sent()).toHaveLength(4);
});
