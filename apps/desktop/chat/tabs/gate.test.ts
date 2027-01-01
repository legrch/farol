import { describe, expect, it } from "vitest";

import { TaskMutationGate } from "./gate";

describe("S35-Q1 task mutation gate", () => {
  it("reports the gate free before anything claims it", () => {
    expect(new TaskMutationGate().inFlight()).toBe(false);
  });

  it("holds the gate from a claim to its release", () => {
    const gate = new TaskMutationGate();
    const mutation = gate.tryEnter();
    expect(gate.inFlight()).toBe(true);
    mutation?.release();
    expect(gate.inFlight()).toBe(false);
  });

  it("refuses a second claim and leaves the first one's", () => {
    const gate = new TaskMutationGate();
    const first = gate.tryEnter();
    expect(gate.tryEnter()).toBeNull();
    expect(gate.inFlight()).toBe(true);
    first?.release();
    expect(gate.inFlight()).toBe(false);
  });

  it("ignores a release from a claim the gate no longer holds", () => {
    const gate = new TaskMutationGate();
    const stale = gate.tryEnter();

    stale?.release();
    const current = gate.tryEnter();
    stale?.release();

    expect(gate.inFlight()).toBe(true);
    current?.release();
    expect(gate.inFlight()).toBe(false);
  });

  it("ignores a second release from the same claim", () => {
    const gate = new TaskMutationGate();
    const mutation = gate.tryEnter();

    mutation?.release();
    mutation?.release();

    expect(gate.inFlight()).toBe(false);
  });
});
