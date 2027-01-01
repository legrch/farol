import fs from "node:fs";
import { expect, it } from "vitest";
import {
  methodKinds,
  requiresOperationID,
  validate,
} from "../../apps/desktop/engine/bridge/wire.ts";

// The examples the Go peer validates too. No provider or native qualification.
const fixture = JSON.parse(
  fs.readFileSync("tests/fixtures/desktop/task-handoff.json", "utf8"),
) as Record<string, Record<string, unknown>>;

it("admits every handoff example and no other field", () => {
  for (const [name, value] of Object.entries(fixture)) {
    expect(validate(name, value), name).toBe(true);
    for (const field of ["parentThreadId", "handleId", "threadId"])
      expect(validate(name, { ...value, [field]: "other" }), name).toBe(false);
  }
});

it("takes the one reason of an empty catalogue and no other", () => {
  const name = "TaskHandoffCatalogue";
  const project = {
    projectId: "project",
    workspaceId: "workspace",
    folder: "/work/project",
    revision: "a".repeat(40),
    provider: "codex",
    model: "scripted",
    sandbox: "read-only",
    approvalPolicy: "on-request",
    expiresAt: "2099-01-01T00:00:00Z",
    see: true,
    control: true,
    capabilities: {
      create: true,
      continue: false,
      resume: false,
      message: false,
      cancel: false,
    },
  };
  const reason = "TASK_CAPABILITY_UNAVAILABLE";
  expect(validate(name, fixture[name])).toBe(true);
  expect(validate(name, { projects: [project] })).toBe(true);
  expect(validate(name, { projects: [] })).toBe(false);
  expect(validate(name, { projects: [project], reason })).toBe(false);
  expect(validate(name, { projects: [], reason: "OTHER" })).toBe(false);
});

it("classifies the handoff reads and effects", () => {
  const handoff = Object.keys(methodKinds).filter((name) =>
    name.startsWith("task.handoff."),
  );
  expect(handoff.filter(requiresOperationID).sort()).toEqual(
    ["continue", "create", "message", "stop"].map(
      (name) => `task.handoff.${name}`,
    ),
  );
  expect(handoff.filter((name) => !requiresOperationID(name)).sort()).toEqual(
    ["catalogue", "list", "operation", "result", "status"].map(
      (name) => `task.handoff.${name}`,
    ),
  );
});

it("bounds messages and pages as the Go peer does", () => {
  const create = fixture.TaskHandoffCreate;
  expect(
    validate("TaskHandoffCreate", { ...create, message: "x".repeat(8192) }),
  ).toBe(true);
  expect(
    validate("TaskHandoffCreate", { ...create, message: "x".repeat(8193) }),
  ).toBe(false);
  expect(validate("TaskHandoffListRequest", { limit: 51 })).toBe(false);
  const rows = Array(51).fill(fixture.TaskHandoffRow);
  expect(validate("TaskHandoffList", { rows: rows.slice(1) })).toBe(true);
  expect(validate("TaskHandoffList", { rows })).toBe(false);
});
