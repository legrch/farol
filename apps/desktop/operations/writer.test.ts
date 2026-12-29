import { expect, it } from "vitest";
import { fakeOperationsLog } from "../../../tests/support/operations-log";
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
