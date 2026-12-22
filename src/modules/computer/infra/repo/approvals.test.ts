import { expect, it } from "vitest";
import type { ComputerApproval } from "../../domain/authority";
import { InMemoryComputerApprovalRepository } from "./approvals";

it("keeps its own copy of each approval", async () => {
  const approval = { computerId: "computer", revision: 1 };
  const repository = new InMemoryComputerApprovalRepository([
    approval as unknown as ComputerApproval,
  ]);
  approval.revision = 2;
  const read = (await repository.get("computer")) as unknown as typeof approval;
  expect(read.revision).toBe(1);
  read.revision = 3;
  expect(await repository.get("computer")).toMatchObject({ revision: 1 });
  expect(await repository.get("other")).toBeNull();
});
