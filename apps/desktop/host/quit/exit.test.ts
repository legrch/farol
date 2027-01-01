import { describe, expect, it, vi } from "vitest";

import { createQuitExit } from "./exit";

function setup(options: {
  drained: boolean;
  launcherGone?: boolean;
  launcherWatched?: boolean;
  recorded?: boolean;
  announced?: boolean;
  terminalStarted?: boolean;
  writeThrows?: boolean;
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
    launcherWatched: () => options.launcherWatched ?? false,
    launcherGone: () => options.launcherGone ?? false,
    drained: () => options.drained,
    recorded: () => options.recorded ?? options.drained,
    announce: (drained) => {
      order.push(drained ? "announce" : "announce-unconfirmed");
      if (options.writeThrows) throw new Error("EPIPE");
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
  it("skips Electron when the launcher is gone and the drain is recorded", () => {
    const { exit, order, run } = setup({ drained: true, launcherGone: true });
    exit();
    expect(order).toEqual(["record", "run:drained-exit"]);
    expect(run).toHaveBeenCalledOnce();
  });

  it.each([false, true])(
    "skips Electron after launcher loss when recording is incomplete (drained %s)",
    (drained) => {
      const { exit, order, gracefulExit } = setup({
        drained,
        recorded: false,
        launcherGone: true,
      });
      exit();
      expect(gracefulExit).not.toHaveBeenCalled();
      expect(order).toEqual(["record", "run:unconfirmed-exit"]);
    },
  );

  it.each([false, true])(
    "skips Electron when a watched launcher's frame fails (throws %s)",
    (writeThrows) => {
      for (const drained of [false, true]) {
        const { exit, run, gracefulExit } = setup({
          drained,
          launcherWatched: true,
          announced: false,
          writeThrows,
        });
        exit();
        expect(gracefulExit).not.toHaveBeenCalled();
        expect(run).toHaveBeenCalledExactlyOnceWith(
          drained ? "drained-exit" : "unconfirmed-exit",
        );
      }
    },
  );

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

  it("says the Quit is unconfirmed, then exits gracefully, when the drain was not confirmed", () => {
    const { exit, order, records, run, gracefulExit } = setup({
      drained: false,
    });
    exit();
    expect(gracefulExit).toHaveBeenCalledTimes(1);
    expect(run).not.toHaveBeenCalled();
    expect(order).toEqual(["record", "announce-unconfirmed", "graceful"]);
    expect(records).toEqual([
      {
        stage: "exit-begin",
        drained: false,
        recorded: false,
        announced: false,
      },
    ]);
  });

  it("says the Quit is unconfirmed when the record did not fully succeed", () => {
    const { exit, order, run, gracefulExit } = setup({
      drained: true,
      recorded: false,
    });
    exit();
    expect(order).toEqual(["record", "announce-unconfirmed", "graceful"]);
    expect(run).not.toHaveBeenCalled();
    expect(gracefulExit).toHaveBeenCalledTimes(1);
  });

  it("exits gracefully when writing the unconfirmed frame throws", () => {
    const { exit, order, gracefulExit } = setup({
      drained: false,
      writeThrows: true,
    });
    exit();
    expect(order).toEqual(["record", "announce-unconfirmed", "graceful"]);
    expect(gracefulExit).toHaveBeenCalledTimes(1);
  });

  it("keeps the graceful exit, with no second frame, when the drained announcement failed", () => {
    const { exit, order, run, gracefulExit } = setup({
      drained: true,
      announced: false,
    });
    exit();
    expect(order).toEqual(["announce", "record", "graceful"]);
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
});
