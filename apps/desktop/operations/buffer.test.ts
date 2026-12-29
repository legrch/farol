import { expect, it } from "vitest";
import { OperationsBuffer } from "./buffer";

const metadata = { source: "You", kind: "chat.turn", target: {} } as const;

it("counts overflow while a batch still occupies the only slot", () => {
  let scheduled = 0;
  const buffer = new OperationsBuffer(Date.now, 1, 1024, () => {
    scheduled++;
  });
  buffer.record(metadata, "unknown", null, 1);
  const { batch, diagnostics } = buffer.beginBatch();
  expect(batch).toHaveLength(1);
  buffer.record(metadata, "unknown", null, 2);
  expect(scheduled).toBe(2);
  expect(buffer.own().counters).toMatchObject({
    droppedEntries: 1,
    unrecordedUncertainEntries: 1,
  });
  buffer.finishBatch(batch, diagnostics, undefined, false);
  expect(buffer.beginBatch().batch).toEqual(batch);
});
