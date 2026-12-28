import { describe, expect, it } from "vitest";
import type { ActivityEntry } from "../../../../../src/ui/renderer/contract";
import { appendActivity, eventEntry } from "./events";

const entry = (id: string): ActivityEntry => ({
  id,
  taskId: "t",
  turnId: "u",
  generation: 0,
  label: "Task",
  kind: "turn.phase",
  at: 1,
  phase: null,
  operation: null,
  code: null,
});

describe("eventEntry", () => {
  const base = {
    ownerId: "o",
    sessionId: "s",
    taskId: "t",
    turnId: "u",
    generation: 2,
    at: 5,
  };
  it("addresses the entry by task, turn, generation and ordinal", () => {
    const made = eventEntry(
      { ...base, kind: "turn.phase", phase: "running" } as never,
      "Label",
      7,
    );
    expect(made).toEqual({
      id: "t:u:2:7",
      taskId: "t",
      turnId: "u",
      generation: 2,
      label: "Label",
      kind: "turn.phase",
      at: 5,
      phase: "running",
      operation: null,
      code: null,
    });
  });
  it("labels an unknown task and hides non-displayable codes", () => {
    const made = eventEntry(
      { ...base, kind: "turn.failed", code: "not a code" } as never,
      undefined,
      1,
    );
    expect(made.label).toBe("Task");
    expect(made.code).toBe("DIAGNOSTIC_CODE_UNAVAILABLE");
  });
});

describe("appendActivity", () => {
  it("keeps only the newest 256 entries", () => {
    const old = Array.from({ length: 256 }, (_, i) => entry(`e${i}`));
    const next = appendActivity(old, entry("new"));
    expect(next).toHaveLength(256);
    expect(next[0]?.id).toBe("e1");
    expect(next.at(-1)?.id).toBe("new");
    expect(old).toHaveLength(256);
  });
});
