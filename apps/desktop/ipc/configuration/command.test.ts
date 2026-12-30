import { describe, expect, it } from "vitest";
import { ProductConfigurationCommandSchema } from "./command.ts";

const id = "11111111-1111-4111-8111-111111111111";

describe("configuration command schema", () => {
  it("accepts bare and parameterised commands", () => {
    for (const command of [
      { kind: "computer.update-commands", commands: "none" },
      { kind: "connector.start" },
      { kind: "connector.start", resume: true },
      { kind: "connector.stop", resume: true },
      { kind: "computer.remove-workspace", workspaceId: id },
      { kind: "onboarding.open-help", destination: "chatgpt" },
    ])
      expect(ProductConfigurationCommandSchema.safeParse(command).success).toBe(
        true,
      );
  });

  it("refuses unknown kinds, unknown keys and bad parameters", () => {
    for (const command of [
      { kind: "unknown" },
      { kind: "computer.update-commands", commands: "workspace" },
      { kind: "computer.update-commands", commands: "full" },
      { kind: "connector.start", extra: 1 },
      { kind: "connector.start", resume: false },
      { kind: "connector.repair", resume: true },
      { kind: "computer.remove-workspace", workspaceId: "x" },
      { kind: "onboarding.open-help", destination: "elsewhere" },
      {
        kind: "computer.update-exclusions",
        workspaceId: id,
        excludedPaths: ["a", "a"],
      },
    ])
      expect(ProductConfigurationCommandSchema.safeParse(command).success).toBe(
        false,
      );
  });
});

it("binds a guide to the visible scope without the settings revision", () => {
  const request = {
    kind: "computer.guide-folder",
    operationId: id,
    workspaceId: id,
    folderIds: [id],
    buildId: "a".repeat(64),
    generation: 1,
    connectorGeneration: 1,
    credential: "missing",
    gitHistoryApproved: false,
  };
  expect(ProductConfigurationCommandSchema.parse(request)).toEqual(request);
  const grant = {
    ...request,
    commands: "workspace",
    previousCommands: "none",
    commandGeneration: 0,
  };
  expect(ProductConfigurationCommandSchema.parse(grant)).toEqual(grant);
  const previousRuntime = "b".repeat(64);
  for (const continues of ["addition", "removal"]) {
    const continuation = { ...request, continues, previousRuntime };
    expect(ProductConfigurationCommandSchema.parse(continuation)).toEqual(
      continuation,
    );
  }
  const read = {
    kind: request.kind,
    operationId: id,
    workspaceId: id,
    observe: true,
  };
  expect(ProductConfigurationCommandSchema.parse(read)).toEqual(read);
  expect(
    ProductConfigurationCommandSchema.safeParse({ ...read, access: "write" })
      .success,
  ).toBe(false);
  expect(
    ProductConfigurationCommandSchema.safeParse({ ...request, observe: true })
      .success,
  ).toBe(false);
  for (const change of [
    { commands: "workspace", commandGeneration: 0 },
    { commands: "full", previousCommands: "invalid", commandGeneration: 0 },
    { commands: "full", previousCommands: "none" },
    { commands: "workspace", previousCommands: "none", commandGeneration: -1 },
    { continues: "" },
    { continues: "other" },
    { previousRuntime },
    { continues: "removal", previousRuntime: "" },
    { folderIds: [] },
    { generation: 0 },
    { revision: 2 },
    { operationId: "bad" },
    { observe: false },
  ])
    expect(
      ProductConfigurationCommandSchema.safeParse({ ...request, ...change })
        .success,
    ).toBe(false);
});
