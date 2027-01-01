import { describe, expect, it } from "vitest";
import {
  validate,
  type TaskHandoffMutation,
} from "../../apps/desktop/engine/bridge/wire.ts";

// Generated shared-wire vectors only. No provider, native runtime or admission.
describe("handed off Task common wire", () => {
  it("keeps unknown receipts distinct and diagnostics bounded", () => {
    const unknown: TaskHandoffMutation = {
      taskId: "t-0123456789abcdef01234567",
      accepted: false,
      receipt: {
        state: "outcome_unknown",
        code: "TASK_OUTCOME_UNKNOWN",
        reference: { threadId: "known-thread" },
        result: "",
        cancelRequested: false,
      },
    };
    expect(validate("TaskHandoffMutation", unknown)).toBe(true);
    expect(
      validate("TaskHandoffMutation", {
        ...unknown,
        receipt: { ...unknown.receipt, state: "retryable" },
      }),
    ).toBe(false);
    expect(
      validate("TaskHandoffMutation", {
        ...unknown,
        receipt: { ...unknown.receipt, code: "private\ndiagnostic" },
      }),
    ).toBe(false);
    expect(
      validate("TaskHandoffMutation", {
        ...unknown,
        receipt: {
          ...unknown.receipt,
          reference: { threadId: "known-thread", accessToken: "not-allowed" },
        },
      }),
    ).toBe(false);
  });
});
