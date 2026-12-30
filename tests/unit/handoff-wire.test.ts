import fs from "node:fs";
import { expect, it } from "vitest";
import {
  methodKinds,
  requiresOperationID,
  validate,
} from "../../apps/desktop/bridge/wire.ts";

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
  expect(validate(name, { projects: [] })).toBe(true);
  expect(validate(name, fixture[name])).toBe(true);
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
