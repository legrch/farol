import { expect, it } from "vitest";
import {
  ProductTaskCommandResultSchema,
  ProductTaskReceiptSchema,
} from "./task";

const state = { revision: 1, tasks: [] };
const failure = { ok: false, state, error: "TASK_CANCEL_FAILED" };

it("requires explicit proof that a failed cancellation never clicked", () => {
  expect(ProductTaskCommandResultSchema.parse(failure)).toEqual(failure);
  expect(ProductTaskReceiptSchema.parse(failure)).toEqual({
    ...failure,
    effect: "unknown",
  });
  const refused = { ...failure, effect: "refused" };
  expect(ProductTaskReceiptSchema.parse(refused)).toEqual(refused);
});

it("rejects a cancellation marker on any other diagnostic", () => {
  for (const error of ProductTaskCommandResultSchema.options[1].shape.error
    .options) {
    if (error === failure.error) continue;
    const reply = { ...failure, error };
    expect(ProductTaskReceiptSchema.parse(reply).effect).toBe(
      error === "TASK_OUTCOME_UNKNOWN" ? "unknown" : "refused",
    );
    expect(
      ProductTaskReceiptSchema.safeParse({ ...reply, effect: "refused" })
        .success,
    ).toBe(false);
  }
});
