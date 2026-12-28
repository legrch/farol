import { expect, it } from "vitest";
import { PendingWorkspaceEditDeliverySchema } from "../../apps/desktop/ipc/configuration/contract";

// The saved record of an undelivered edit, as the window reads it. Its
// delivery is Go's and is tested there.
it("keeps legacy delivery bytes distinct from a complete Go identity", () => {
  const legacy = {
    operationId: "11111111-1111-4111-8111-111111111111",
    workspaceId: "22222222-2222-4222-8222-222222222222",
    relativePath: "note.md",
    computerGeneration: 4,
    submittedAt: "2026-10-04T20:00:00.000Z",
  };
  expect(PendingWorkspaceEditDeliverySchema.parse(legacy)).toEqual(legacy);
  const go = {
    ...legacy,
    backend: "go-owner-v2",
    profileId: "33333333-3333-4333-8333-333333333333",
    beforeSha256: "a".repeat(64),
  };
  expect(PendingWorkspaceEditDeliverySchema.parse(go)).toEqual(go);
  for (const key of ["backend", "profileId", "beforeSha256"] as const) {
    const crossed = { ...go };
    delete (crossed as Record<string, unknown>)[key];
    expect(PendingWorkspaceEditDeliverySchema.safeParse(crossed).success).toBe(
      false,
    );
  }
  expect(
    PendingWorkspaceEditDeliverySchema.safeParse({
      ...go,
      backend: "typescript",
    }).success,
  ).toBe(false);
});
