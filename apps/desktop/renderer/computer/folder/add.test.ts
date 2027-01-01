import { describe, expect, it } from "vitest";
import {
  answer,
  answeredResult,
  snapshot,
  workspaceId,
} from "../../../../../tests/renderer/adopt-fixture";
import type { ProductConfigurationEvidence } from "../../../ipc/configuration/contract";
import type { Command } from "../../kit/steps";
import { addFolder } from "./add";

const added = {
  kind: "computer.workspace-selection",
  workspaceId,
  revision: 2,
} as ProductConfigurationEvidence;
const sent = { id: "i", state: "applied", code: null } as const;
const steps = addFolder(
  { kind: "computer.add-workspace" } as Command<"computer.add-workspace">,
  "i",
  snapshot(),
);
const settled = (
  evidence: ProductConfigurationEvidence | undefined,
  result: Parameters<NonNullable<typeof steps.settle>>[1] = sent,
) => steps.settle?.(answer(answeredResult({}), { evidence }), result);

describe("the folder an Add brought", () => {
  it("stays on the command that asked for it", () => {
    expect(settled(added)).toEqual({
      ends: { ...sent, addedFolder: { workspaceId, revision: 2 } },
    });
  });

  it("is not named where nothing was added", () => {
    expect(settled(undefined)).toBeNull();
    expect(
      settled(added, { id: "i", state: "refused", code: "CANCELLED" }),
    ).toBeNull();
  });
});
