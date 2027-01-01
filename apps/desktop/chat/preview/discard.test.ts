import { expect, it } from "vitest";
import type { ProductConfigurationResult } from "../../ipc/configuration/contract";
import { refusedDiscard, unbegun } from "./discard";

const operationId = "11111111-1111-4111-8111-111111111111";
const refused = {
  ok: false,
  error: "SETTINGS_UNAVAILABLE",
  snapshot: { status: "error", error: "SETTINGS_NOT_FOUND" },
} as ProductConfigurationResult;

it("says what the preview of a refused Discard allows next", () => {
  for (const next of ["again", "blocked"] as const)
    expect(refusedDiscard(operationId, refused, next)).toEqual({
      ...refused,
      discard: { operationId, next },
    });
});

it("lets only a Discard that never began be asked again", () => {
  expect(
    unbegun({ kind: "chatgpt.cancel-readonly-task", operationId }, refused),
  ).toEqual({ ...refused, discard: { operationId, next: "again" } });
  expect(unbegun({ kind: "model.rollback" }, refused)).toBe(refused);
  expect(unbegun(undefined, refused)).toBe(refused);
});
