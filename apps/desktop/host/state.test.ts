import { describe, expect, it } from "vitest";
import { quitCells } from "./state";

describe("quit cells", () => {
  it("starts untraced, in startup and not drained", () => {
    const quit = quitCells();
    expect(quit.trace.get()).toBeNull();
    expect(quit.tracePhase.get()).toBe("startup");
    expect(quit.drained.get()).toBe(false);
  });

  it("lets a getter lent before a write see it", () => {
    const quit = quitCells();
    const drained = () => quit.drained.get();
    quit.drained.set(true);
    quit.tracePhase.set("running");
    expect(drained()).toBe(true);
    expect(quit.tracePhase.get()).toBe("running");
  });

  it("gives each owner its own group", () => {
    const first = quitCells();
    first.drained.set(true);
    expect(quitCells().drained.get()).toBe(false);
  });
});
