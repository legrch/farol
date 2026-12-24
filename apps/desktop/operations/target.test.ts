import { createHash } from "node:crypto";
import { describe, expect, it } from "vitest";
import type { OperationEntry } from "../renderer/operations-contract";
import {
  namesDigest,
  resolveOperationEntries,
  unknownWorkspace,
} from "./target";

const hash = (id: string) => createHash("sha256").update(id).digest("hex");
const entry = (target: object) => ({
  id: "00000000-0000-4000-8000-000000000001",
  at: 1,
  source: "You",
  kind: "chat.turn",
  target,
  outcome: "unknown",
  code: null,
  durationMs: 0,
});
const resolved = (target: object, labels: string[]) =>
  resolveOperationEntries(
    [entry(target) as unknown as OperationEntry],
    labels.map((label) => ({ workspaceId: "w1", label })),
  )[0]?.target;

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

// The core takes the same digest (apps/engine/modules/computer/domain/audit).
it("digests the names as the log's owner does, whatever their order", () => {
  const one = { workspaceId: "w1", label: "One" };
  const two = { workspaceId: "w2", label: "Проект 🗂 <&>" };
  const want =
    "d6328fe1ad68ad32b0a622e1e489a9816fd2cc48651f6dea30b847fab8b04bec";
  expect(namesDigest([one, two])).toBe(want);
  expect(namesDigest([two, one])).toBe(want);
  for (const other of [[one], [one, { ...two, label: "Two" }], []])
    expect(namesDigest(other)).not.toBe(want);
});
