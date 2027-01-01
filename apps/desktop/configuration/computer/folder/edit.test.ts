import { describe, expect, it, vi } from "vitest";
import { ProductConfigurationResultSchema } from "../../../ipc/configuration/contract";
import {
  mutation,
  fixture,
  done,
  operationId,
} from "../../../../../tests/support/folder";

describe("a guarded edit", () => {
  it("leaves a lost edit answer without an offer", async () => {
    const f = fixture({ observe: { status: "unknown" } });
    const result = await f.run({
      kind: "computer.observe-workspace-edit",
      operationId,
    });
    expect(result).not.toHaveProperty("offered");
  });

  it("keeps the offer when a stored refusal needs a fallback message", async () => {
    const f = fixture({
      observe: {
        status: "done",
        code: "NEW_EDIT_FAILURE",
        answer: { status: "done", offered: operationId },
      },
    });
    const result = await f.run({
      kind: "computer.observe-workspace-edit",
      operationId,
    });
    expect(ProductConfigurationResultSchema.parse(result)).toMatchObject({
      ok: false,
      offered: operationId,
    });
  });

  it("waits for an edit longer than the deadline it gives Go", async () => {
    vi.spyOn(Date, "now").mockReturnValue(1_000_000);
    const f = fixture({ observe: done({ mutation }) });
    await f.run({ kind: "computer.observe-workspace-edit", operationId });
    expect(f.asked[0]!.body.deadlineMillis).toBe(String(1_000_000 + 14_000));
    expect(f.waits).toEqual([15_000]);
    vi.restoreAllMocks();
  });
});
