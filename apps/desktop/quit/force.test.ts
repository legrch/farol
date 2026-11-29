import { describe, expect, it, vi } from "vitest";

import { createForceQuit } from "./force";

describe("Force Quit", () => {
  it("asks the single terminal owner to end the process for the force reason", () => {
    const run = vi.fn();
    const force = createForceQuit({ terminal: { run } });
    force();
    expect(run).toHaveBeenCalledWith("force");
  });

  it("leaves a repeated press to the terminal owner's latch", () => {
    const run = vi.fn();
    const force = createForceQuit({ terminal: { run } });
    force();
    force();
    expect(run).toHaveBeenCalledTimes(2);
  });
});
