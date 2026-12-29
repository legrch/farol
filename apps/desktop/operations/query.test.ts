import { expect, it } from "vitest";
import { fakeOperationsLog } from "../../../tests/support/operations-log";
import { OperationsQuery } from "./query";
import { OperationsWriter } from "./writer";

const metadata = { source: "You", kind: "chat.turn", target: {} } as const;

it("retains the last good rows across a failed read and recovers on the next revision check", async () => {
  const log = fakeOperationsLog();
  const writer = new OperationsWriter(() => log.link, Date.now, 16, 4096, 250);
  const query = new OperationsQuery(writer);
  writer.buffer.record(metadata, "unknown", null, 1);
  await writer.flush(5000);
  const first = await query.view("", 5000);
  expect(first).toMatchObject({ entries: [{ kind: metadata.kind }] });
  const held = (first as { revision: string }).revision;
  log.intercept = (method) =>
    method === "operation.log.snapshot"
      ? Promise.reject(Error("read interrupted"))
      : undefined;
  expect(await query.view("", 5000)).toMatchObject({
    revision: held,
    entries: [{ kind: metadata.kind }],
    readIncomplete: true,
  });
  log.intercept = undefined;
  const recovered = await query.view(held, 5000);
  expect(recovered).toMatchObject({ revision: held });
  expect(recovered).not.toHaveProperty("readIncomplete");
  expect(recovered).not.toHaveProperty("entries");
  await writer.shutdown(5000);
});
