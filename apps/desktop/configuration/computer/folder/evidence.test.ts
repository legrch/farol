import { describe, expect, it } from "vitest";
import {
  mutation,
  fixture,
  done,
  operationId,
} from "../../../../../tests/support/folder";

describe("a guarded edit", () => {
  it("shows the outcome of an edit, observed and acknowledged by its operation", async () => {
    const f = fixture({
      observe: done({
        offered: operationId,
        mutation: { ...mutation, redelivered: true },
      }),
    });
    await expect(
      f.run({ kind: "computer.observe-workspace-edit", operationId }),
    ).resolves.toMatchObject({
      offered: operationId,
      evidence: {
        kind: "computer.workspace-mutation",
        bytes: 6,
        beforeSha256: "a".repeat(64),
        afterSha256: "b".repeat(64),
        redelivered: true,
      },
    });
    await expect(
      f.run({ kind: "computer.ack-workspace-edit", operationId }),
    ).resolves.toMatchObject({ ok: true });
    expect(f.shapes).toEqual([]);
  });
});
