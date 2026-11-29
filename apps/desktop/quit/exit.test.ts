import { describe, expect, it, vi } from "vitest";

import { createQuitExit } from "./exit";

function setup(options: {
  drained: boolean;
  recorded?: boolean;
  announced?: boolean;
  terminalStarted?: boolean;
}) {
  const order: string[] = [];
  const records: unknown[] = [];
  const run = vi.fn((reason: string) => void order.push(`run:${reason}`));
  const gracefulExit = vi.fn(() => void order.push("graceful"));
  const exit = createQuitExit({
    trace: () => ({
      record: (event) => {
        records.push(event);
        order.push("record");
      },
    }),
    drained: () => options.drained,
    recorded: () => options.recorded ?? options.drained,
    announce: () => {
      order.push("announce");
      return options.announced ?? true;
    },
    gracefulExit,
    terminal: {
      run: run as never,
      started: () => options.terminalStarted ?? false,
    },
  });
  return { exit, order, records, run, gracefulExit };
}

describe("Quit exit", () => {
  it("hands a fully recorded, announced drained Quit to the terminal owner", () => {
    const { exit, order, records, run, gracefulExit } = setup({
      drained: true,
    });
    exit();
    expect(run).toHaveBeenCalledWith("drained-exit");
    expect(gracefulExit).not.toHaveBeenCalled();
    expect(order).toEqual(["announce", "record", "run:drained-exit"]);
    expect(records).toEqual([
      { stage: "exit-begin", drained: true, recorded: true, announced: true },
    ]);
  });

  it("keeps the graceful exit, announcing nothing, when the drain was not confirmed", () => {
    const { exit, order, records, run, gracefulExit } = setup({
      drained: false,
    });
    exit();
    expect(gracefulExit).toHaveBeenCalledTimes(1);
    expect(run).not.toHaveBeenCalled();
    expect(order).toEqual(["record", "graceful"]);
    expect(records).toEqual([
      {
        stage: "exit-begin",
        drained: false,
        recorded: false,
        announced: false,
      },
    ]);
  });

  it("does not announce and keeps the graceful exit when the record did not fully succeed", () => {
    const { exit, order, run, gracefulExit } = setup({
      drained: true,
      recorded: false,
    });
    exit();
    expect(order).toEqual(["record", "graceful"]);
    expect(order).not.toContain("announce");
    expect(run).not.toHaveBeenCalled();
    expect(gracefulExit).toHaveBeenCalledTimes(1);
  });

  it("keeps the graceful exit without a launcher to reap a killed child", () => {
    const { exit, run, gracefulExit } = setup({
      drained: true,
      announced: false,
    });
    exit();
    expect(gracefulExit).toHaveBeenCalledTimes(1);
    expect(run).not.toHaveBeenCalled();
  });

  it("stands down for a terminal run that already started: trace reason only, no graceful exit, no announcement", () => {
    for (const drained of [false, true]) {
      const { exit, order, run, gracefulExit } = setup({
        drained,
        terminalStarted: true,
      });
      exit();
      expect(gracefulExit).not.toHaveBeenCalled();
      expect(order).toEqual(["run:exit-after-force"]);
      expect(run).toHaveBeenCalledTimes(1);
    }
  });

  it("runs once however often it is called", () => {
    const { exit, run } = setup({ drained: true });
    exit();
    exit();
    expect(run).toHaveBeenCalledTimes(1);
  });
});
