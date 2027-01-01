import { describe, expect, it } from "vitest";
import type { FolderCommand } from "./commands";
import {
  fixture,
  every,
  apply,
  workspaceId,
  operationId,
} from "../../../../../tests/support/folder";

// Every command, what the window reads where its answer is lost, and how often
// Go is asked before that.
const commands: [FolderCommand, string][] = [
  [{ kind: "computer.choose-workspace" }, "SETTINGS_UNAVAILABLE"],
  [
    { kind: "computer.add-workspace", selectionId: operationId },
    "SETTINGS_WRITE_FAILED",
  ],
  [
    { kind: "computer.list-workspace", workspaceId, relativePath: "." },
    "WORKSPACE_READ_FAILED",
  ],
  [
    {
      kind: "computer.search-workspace",
      workspaceId,
      relativePath: ".",
      pattern: "x",
    },
    "WORKSPACE_READ_FAILED",
  ],
  [
    { kind: "computer.prepare-workspace-edit", workspaceId },
    "SETTINGS_UNAVAILABLE",
  ],
  [apply, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"],
  [
    { kind: "computer.observe-workspace-edit", operationId },
    "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  ],
  [
    { kind: "computer.ack-workspace-edit", operationId },
    "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
  ],
  [
    { kind: "computer.cancel-workspace-edit", operationId },
    "SETTINGS_UNAVAILABLE",
  ],
];

describe("a folder command", () => {
  it.each(commands)(
    "%o is asked once when its answer is lost",
    async (command, code) => {
      const f = fixture(every({ status: "unknown" }));
      await expect(f.run(command)).resolves.toMatchObject({
        ok: false,
        error: code,
      });
      expect(f.asked).toHaveLength(1);
      expect(f.shapes).toEqual([]);
    },
  );

  it.each(commands)("%o does nothing without a core", async (command) => {
    const f = fixture();
    f.state.served = false;
    await expect(f.run(command)).resolves.toMatchObject({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(f.asked).toEqual([]);
    expect(f.selectedWorkspace).not.toHaveBeenCalled();
    expect(f.pickedWorkspaceFile).not.toHaveBeenCalled();
  });
});
