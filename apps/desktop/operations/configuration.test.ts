import { describe, expect, it } from "vitest";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import {
  configurationOperation,
  configurationResultTarget,
} from "./configuration";

// Inert values only: the functions read a few fields and build metadata.
const command = (value: object) =>
  configurationOperation(value as unknown as ProductConfigurationCommand);
const target = (value: object) =>
  configurationResultTarget(value as unknown as ProductConfigurationResult);

describe("configuration operation metadata", () => {
  it("names who the command comes from by its kind", () => {
    expect(command({ kind: "model.select" }).source).toBe("Codex");
    expect(command({ kind: "connector.open" }).source).toBe("Setup");
    expect(command({ kind: "workspace.remove" }).source).toBe("You");
    expect(
      command({ kind: "chatgpt.run-deep-test", test: "connection" }),
    ).toMatchObject({
      kind: "chatgpt.run-connection-test",
      source: "You",
    });
  });

  it("keeps the workspace and the path, and no other text", () => {
    expect(
      command({
        kind: "computer.read-file",
        workspaceId: "w1",
        relativePath: "a.txt",
        body: "private",
      }).target,
    ).toEqual({ workspace: "w1", relativePath: "a.txt" });
    expect(command({ kind: "computer.run-git-status" }).target).toEqual({
      command: "git",
      relativePath: ".",
    });
  });

  it("takes a target only from an accepted receipt", () => {
    const evidence = { kind: "computer.workspace-command", workspaceId: "w1" };
    const ready = { status: "ready" };
    expect(target({ ok: true, snapshot: ready, evidence })).toEqual({
      workspace: "w1",
      command: "git",
      relativePath: ".",
    });
    expect(target({ ok: false, snapshot: ready, evidence })).toEqual({});
    expect(
      target({ ok: true, snapshot: { status: "failed" }, evidence }),
    ).toEqual({});
  });
});
