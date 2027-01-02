import { expect, it } from "vitest";
import {
  CommandRequestSchema,
  CommandListSchema,
  CommandStoppedSchema,
} from "./commands";

const command = {
  commandId: "job",
  startedAt: "42",
  state: "running",
  canStop: true,
};

it("accepts masked commands and rejects extra fields at every boundary", () => {
  const list = { commands: [command], more: false };
  expect(CommandListSchema.safeParse(list).success).toBe(true);
  for (const extra of [
    { method: "exec" },
    { commandId: "" },
    { state: "done" },
    { startedAt: "-1" },
  ]) {
    expect(
      CommandListSchema.safeParse({
        ...list,
        commands: [{ ...command, ...extra }],
      }).success,
    ).toBe(false);
  }
  expect(CommandListSchema.safeParse({ ...list, extra: true }).success).toBe(
    false,
  );
  expect(
    CommandStoppedSchema.safeParse({ ended: true, extra: true }).success,
  ).toBe(false);
  for (const request of [
    { kind: "list", commandId: "a" },
    { kind: "stop", commandId: "a", operationId: "other" },
    { kind: "stop", commandId: " " },
    { kind: "run" },
  ]) {
    expect(CommandRequestSchema.safeParse(request).success).toBe(false);
  }
});

it("accepts only the local client when a command has a client", () => {
  for (const client of [
    "claude-local",
    "",
    "chatgpt",
    "other",
    null,
    0,
    undefined,
  ]) {
    const valid = client === "claude-local";
    expect(
      CommandStoppedSchema.safeParse({ ended: true, client }).success,
    ).toBe(valid);
    expect(
      CommandRequestSchema.safeParse({ kind: "stop", commandId: "job", client })
        .success,
    ).toBe(valid);
    expect(
      CommandListSchema.safeParse({
        commands: [{ ...command, client }],
        more: false,
      }).success,
    ).toBe(valid);
  }
});
