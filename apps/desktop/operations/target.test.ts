import { createHash } from "node:crypto";
import { describe, expect, it } from "vitest";
import type { OperationsSnapshot } from "../renderer/operations-contract";
import { resolveOperationsSnapshot, unknownWorkspace } from "./target";

const hash = (id: string) => createHash("sha256").update(id).digest("hex");
const entry = (target: object) => ({
  id: "00000000-0000-4000-8000-000000000001",
  at: 1,
  source: "You",
  kind: "computer.read-file",
  target,
  outcome: "unknown",
  code: null,
  durationMs: 0,
});
const resolved = (target: object, labels: string[]) =>
  resolveOperationsSnapshot(
    {
      entries: [entry(target)],
      corruptLines: 0,
      unmappedCodes: 0,
      rejectedMetadata: 0,
      recentRejections: [],
      writeFailures: 0,
      droppedEntries: 0,
      unrecordedUncertainEntries: 0,
    } as unknown as OperationsSnapshot,
    labels.map((label) => ({ workspaceId: "w1", label })),
  ).entries[0]?.target;

describe("operation target", () => {
  const stored = {
    workspace: "Stored name",
    workspaceIdentity: hash("w1"),
    relativePath: "a.txt",
  };

  it("shows the owner's label for a proven identity", () => {
    expect(resolved(stored, ["Project"])).toEqual({
      ...stored,
      workspace: "Project",
    });
  });

  it("never names a workspace from the stored text alone", () => {
    // No configured workspace, or two that claim the same identity.
    for (const labels of [[], ["One", "Two"]])
      expect(resolved(stored, labels)).toEqual({
        workspace: unknownWorkspace,
      });
  });
});
