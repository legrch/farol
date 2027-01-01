import { expect, it, vi } from "vitest";
import {
  op,
  otherOp,
  snapshot,
} from "../../../../../tests/renderer/adopt-fixture";
import { acknowledgeDelivery, observeDelivery } from "./deliver";

it("acknowledges only the delivery the window shows", async () => {
  const configure = vi.fn(async (_command: unknown, id: string) => ({
    id,
    state: "applied" as const,
    code: null,
  }));
  const port = {
    configure,
    getSnapshot: () => snapshot({ workspaceEditDelivery: op }),
  };
  expect(await acknowledgeDelivery(port, otherOp)).toEqual({
    id: `ack:${otherOp}`,
    state: "refused",
    code: "EXACT_DELIVERED_EDIT_REQUIRED",
  });
  expect(configure).not.toHaveBeenCalled();
  await observeDelivery(port, otherOp);
  await acknowledgeDelivery(port, op);
  expect(configure.mock.calls).toEqual([
    [
      { kind: "computer.observe-workspace-edit", operationId: otherOp },
      `observe:${otherOp}`,
    ],
    [{ kind: "computer.ack-workspace-edit", operationId: op }, `ack:${op}`],
  ]);
});
