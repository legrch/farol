import { describe, expect, it } from "vitest";
import {
  op,
  snapshot,
  answeredResult,
  answer,
} from "../../../../../tests/renderer/adopt-fixture";
import { acknowledgeEdit } from "./adopt";

describe("the steps of a guarded edit", () => {
  it("records an acknowledged delivery once it was the pending one", () => {
    const steps = acknowledgeEdit(
      { kind: "computer.ack-workspace-edit", operationId: op },
      "i",
      snapshot(),
    );
    const reply = answeredResult({});
    expect(steps.deliver?.(answer(reply))).toBeNull();
    const before = snapshot({ workspaceEditDelivery: op });
    expect(steps.deliver?.(answer(reply, { before }))).toEqual({
      deliveredEdits: [op],
    });
  });
});
