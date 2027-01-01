import { afterEach, describe, expect, it, vi } from "vitest";
import { validate } from "../../engine/bridge/wire";
import {
  answeredCommands,
  countedRestarts,
  startConnectorResume,
} from "./launch";
import { createConnectorStops } from "./stops";
import { settings } from "../../../../tests/renderer/fixture";
import type { ProductConfigurationSnapshot } from "../../ipc/configuration/contract";

// The desktop's two words to Go about a launch and an answered command, over a
// scripted connection. No core or process.
function harness(
  status: "done" | "refused" | "unknown" = "done",
  outcome?: string,
) {
  const looked = { drifts: [], vanished: 0, withdrawn: false };
  const resume = vi.fn(async (_signal?: unknown): Promise<object> => ({
    status,
    ...(outcome ? { answer: { status, outcome, folders: looked } } : {}),
  }));
  const stop = vi.fn(async (_kind: string) => ({ status: "done" as string }));
  const stops = createConnectorStops(
    () => false,
    () => null,
  );
  const stages: string[] = [];
  const events: string[] = [];
  const ports = {
    connection: (): {
      resume: typeof resume;
      stop: typeof stop;
      seen?: never;
    } | null => ({ resume, stop }),
    stops,
    replaced: null as { ran: boolean } | null,
    restarts: [] as { atMillis: string }[],
    launch: {
      environment: "preview",
      buildEnvironment: "preview",
      previousRunClean: true,
    },
    facts: {
      changed: vi.fn(async () => {
        events.push("facts");
        return true;
      }),
    },
    cancelled: () => false,
    desktopAdmission: { closed: () => false, quitInProgress: () => false },
    startupStage: (stage: string) => stages.push(stage),
    window: () => ({
      isDestroyed: () => false,
      webContents: { send: () => events.push("changed") },
    }),
    startConnectorTransportWatch: () => events.push("watch"),
    finishConnectionCheck: () => events.push("checked"),
  };
  const run = () =>
    startConnectorResume(
      ports as unknown as Parameters<typeof startConnectorResume>[0],
    );
  return { ports, resume, stop, stops, stages, events, run };
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("the launch resume", () => {
  it.each([
    ["done", "started", "connector-resumed"],
    ["done", "passed", "connector-resume-skipped"],
    ["refused", "refused", "connector-resume-refused"],
    ["unknown", undefined, "connector-resume-failed"],
  ] as const)("tells Go once and stages %s %s", async (status, out, stage) => {
    const h = harness(status, out);
    await h.run();
    expect(h.resume).toHaveBeenCalledOnce();
    expect(h.stages).toContain(stage);
    expect(h.events).toContain("checked");
  });

  // An owner's Connect or Stop during the start takes the connector over. Go
  // still has to hear of the launch: it looks after a file mark only from then.
  // One call says both, so the takeover cannot be lost on its way.
  it("tells Go of a launch that starts nothing after the owner took over", async () => {
    const h = harness("done", "skipped");
    h.ports.cancelled = () => true;
    await h.run();
    expect(h.resume.mock.calls).toEqual([
      [{ kind: "launch", launch: { ...h.ports.launch, mayStart: false } }],
    ]);
    expect(h.stages).toEqual(["connector-resume-skipped"]);
  });

  it("tells Go of no launch once the desktop is closed", async () => {
    const h = harness();
    h.ports.desktopAdmission.closed = () => true;
    await h.run();
    expect(h.resume).not.toHaveBeenCalled();
    expect(h.stages).toEqual(["connector-resume-skipped"]);
  });

  it("tells Go of no launch where the desktop closed during a Stop", async () => {
    const h = harness();
    h.stops.previousRun(false);
    h.stop.mockImplementation(async () => {
      h.ports.desktopAdmission.closed = () => true;
      return { status: "done" };
    });
    await h.run();
    expect(h.stop).toHaveBeenCalledOnce();
    expect(h.resume).not.toHaveBeenCalled();
    expect(h.stages).toEqual(["connector-resume-skipped"]);
  });

  it("can say that this core takes the place of a lost one", async () => {
    const h = harness("done", "started");
    h.ports.launch.previousRunClean = false;
    h.ports.replaced = { ran: true };
    h.ports.restarts = [{ atMillis: "1" }];
    await h.run();
    const { restarts } = h.ports;
    const launch = {
      ...h.ports.launch,
      successor: true,
      restarts,
      mayStart: true,
    };
    expect(h.resume.mock.calls).toEqual([[{ kind: "launch", launch }]]);
    expect(validate("ComputerResumeSignal", { kind: "launch", launch })).toBe(
      true,
    );
    expect(h.stop).not.toHaveBeenCalled();
  });

  it.each([
    [true, true],
    [false, false],
  ])(
    "counts a start in place of a lost core also where the connector did not run (clean run before: %s)",
    async (clean, counts) => {
      const h = harness("done", "started");
      h.ports.launch.previousRunClean = clean;
      h.ports.replaced = { ran: false };
      await h.run();
      const launch = {
        ...h.ports.launch,
        ...(counts ? { successor: true } : {}),
        mayStart: true,
      };
      expect(h.resume.mock.calls).toEqual([[{ kind: "launch", launch }]]);
    },
  );

  it("keeps the count of restarts over a core that was never told of it", () => {
    const before = [{ atMillis: "1" }];
    const later = [...before, { atMillis: "2" }];
    expect(countedRestarts({ restarts: later }, before)).toBe(later);
    expect(countedRestarts({ restarts: [] }, before)).toBe(before);
    expect(countedRestarts(undefined, before)).toBe(before);
  });

  it("stops first what the owner had stopped without an answer", async () => {
    const h = harness("done", "skipped");
    h.stops.previousRun(false);
    h.stop.mockImplementationOnce(async () => {
      expect(h.resume).not.toHaveBeenCalled();
      return { status: "done" };
    });
    await h.run();
    expect(h.stop).toHaveBeenCalledExactlyOnceWith("renewed");
    expect(h.stops.answered()).toBe(true);
    expect(h.resume).toHaveBeenCalledOnce();
  });

  it("lets Go start nothing, now or later, where that Stop was not done", async () => {
    const h = harness("done", "skipped");
    h.ports.replaced = { ran: true };
    h.stops.previousRun(false);
    h.stop.mockResolvedValueOnce({ status: "unknown" });
    await h.run();
    const launch = {
      ...h.ports.launch,
      previousRunClean: false,
      mayStart: false,
    };
    expect(h.resume.mock.calls).toEqual([[{ kind: "launch", launch }]]);
  });

  it("stops nothing the owner took over meanwhile", async () => {
    const h = harness("done", "skipped");
    h.stops.previousRun(false);
    h.ports.cancelled = () => true;
    await h.run();
    expect(h.stop).not.toHaveBeenCalled();
    expect(h.resume).toHaveBeenCalledOnce();
  });

  it("always ends the startup connection check, without a core too", async () => {
    const h = harness();
    h.ports.connection = () => null;
    await h.run();
    expect(h.resume).not.toHaveBeenCalled();
    expect(h.stages).toEqual(["connector-resume-skipped"]);
    expect(h.events).toContain("checked");
  });
});

// Go looks at the approved folders inside the launch. The desktop logs what it
// says of them, and never reads a missing word as leave to start.
describe("the folders of a launch", () => {
  const drift = (found: object) =>
    "FAROL_WORKSPACE_ROOT_DRIFT:" + JSON.stringify(found);
  const observed = (found: string) =>
    "FAROL_WORKSPACE_ROOT_OBSERVED:" + JSON.stringify({ drift: found });
  const warnings = () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    return () => warn.mock.calls.map(([line]) => line);
  };
  const reply = (folders?: object) => ({
    status: "done",
    answer: { status: "done", ...(folders ? { folders } : {}) },
  });

  it("are looked at once Go holds the facts", async () => {
    const lines = warnings();
    const h = harness("done", "started");
    h.resume.mockImplementationOnce(async () => {
      expect(h.events).toEqual(["facts"]);
      return reply({ drifts: [], vanished: 0, withdrawn: false });
    });
    await h.run();
    expect(h.resume).toHaveBeenCalledOnce();
    expect(lines()).toEqual([]);
  });

  it.each<[string, object, string[]]>([
    [
      "each drift and the vanished folders Go withdrew",
      reply({
        drifts: ["device-renumbered", "unmeasured"],
        vanished: 1,
        withdrawn: true,
      }),
      [
        observed("device-renumbered"),
        observed("unmeasured"),
        drift({ workspaces: 1, withdrawn: true }),
      ],
    ],
    [
      "a vanished folder whose evidence Go left",
      reply({
        drifts: [],
        vanished: 1,
        withdrawn: false,
        code: "CONNECTOR_STOP_REQUIRED",
      }),
      [
        drift({
          workspaces: 1,
          withdrawn: false,
          code: "CONNECTOR_STOP_REQUIRED",
        }),
      ],
    ],
    [
      "another change that holds the authority",
      reply({
        drifts: [],
        vanished: 0,
        withdrawn: false,
        code: "AUTHORITY_CHANGE_IN_PROGRESS",
      }),
      [
        drift({
          workspaces: 0,
          withdrawn: false,
          code: "AUTHORITY_CHANGE_IN_PROGRESS",
        }),
      ],
    ],
    [
      "a lost answer",
      { status: "unknown" },
      [
        drift({
          workspaces: 0,
          withdrawn: false,
          code: "SETTINGS_WRITE_FAILED",
        }),
      ],
    ],
    [
      "a refused call",
      { status: "refused", code: "SETTINGS_UNAVAILABLE" },
      [
        drift({
          workspaces: 0,
          withdrawn: false,
          code: "SETTINGS_UNAVAILABLE",
        }),
      ],
    ],
    ["nothing of a launch that was made before", reply(), []],
  ])("logs %s, and asks once", async (_name, answer, logged) => {
    const lines = warnings();
    const h = harness();
    h.resume.mockResolvedValueOnce(answer);
    await h.run();
    expect(h.resume).toHaveBeenCalledOnce();
    expect(lines()).toEqual(logged);
  });

  it("allow no start over facts Go does not hold, and Go still hears of it", async () => {
    const lines = warnings();
    const h = harness("done", "skipped");
    h.ports.facts.changed.mockResolvedValueOnce(false);
    h.resume.mockResolvedValueOnce(
      reply({ drifts: [], vanished: 0, withdrawn: true }),
    );
    await h.run();
    expect(h.resume.mock.calls).toEqual([
      [{ kind: "launch", launch: { ...h.ports.launch, mayStart: false } }],
    ]);
    expect(lines()).toEqual([
      drift({ workspaces: 0, withdrawn: false, code: "SETTINGS_UNAVAILABLE" }),
    ]);
  });

  it("are named unknown without a core", async () => {
    const lines = warnings();
    const h = harness();
    h.ports.connection = () => null;
    h.ports.facts.changed.mockResolvedValueOnce(false);
    await h.run();
    expect(lines()).toEqual([
      drift({ workspaces: 0, withdrawn: false, code: "SETTINGS_UNAVAILABLE" }),
    ]);
  });

  describe("where the call never reached Go", () => {
    const unrun = {
      status: "refused",
      code: "SETTINGS_UNAVAILABLE",
      unrun: true,
    };

    async function launched(
      replies: object[],
      during: (h: ReturnType<typeof harness>) => void = () => {},
    ) {
      vi.useFakeTimers();
      warnings();
      const h = harness();
      h.resume.mockImplementation(async () => {
        during(h);
        return replies.shift() ?? unrun;
      });
      const run = h.run();
      await vi.runAllTimersAsync();
      await run;
      return h;
    }

    it("are asked for again", async () => {
      const h = await launched([unrun, unrun, reply()]);
      expect(h.resume).toHaveBeenCalledTimes(3);
    });

    it("are given up after five tries", async () => {
      const h = await launched([]);
      expect(h.resume).toHaveBeenCalledTimes(5);
      expect(h.stages).toEqual(["connector-resume-refused"]);
    });

    it("are not asked of a core that is gone", async () => {
      const h = await launched([{ ...unrun, gone: true }]);
      expect(h.resume).toHaveBeenCalledOnce();
    });

    it("are not asked for once the desktop is closed", async () => {
      const h = await launched([], (made) => {
        made.ports.desktopAdmission.closed = () => true;
      });
      expect(h.resume).toHaveBeenCalledOnce();
    });

    it("are not asked for where the desktop closed in the pause", async () => {
      const h = await launched([], (made) => {
        setTimeout(() => {
          made.ports.desktopAdmission.closed = () => true;
        }, 50);
      });
      expect(h.resume).toHaveBeenCalledOnce();
    });

    it("allow no start that the owner took over meanwhile", async () => {
      const h = await launched([unrun, reply()], (made) => {
        made.ports.cancelled = () => true;
      });
      expect(
        h.resume.mock.calls.map(
          ([signal]) =>
            (signal as { launch: { mayStart: boolean } }).launch.mayStart,
        ),
      ).toEqual([true, false]);
    });
  });
});

describe("an answered command", () => {
  const ready = (outcomeUnknown: boolean): ProductConfigurationSnapshot => {
    const held = settings();
    held.setup.computer.outcomeUnknown = outcomeUnknown;
    return { status: "ready", settings: held };
  };

  it("is told to Go after its reply, also when it failed", async () => {
    const resume = vi.fn(async () => ({ status: "done" as const }));
    const around = answeredCommands(() => ({ resume }) as never);
    const reply = { snapshot: ready(false) };
    expect(await around(async () => reply)).toBe(reply);
    await expect(
      around(async () => {
        throw new Error("lost");
      }),
    ).rejects.toThrow("lost");
    expect(resume.mock.calls).toEqual([
      [{ kind: "answered" }],
      [{ kind: "answered" }],
    ]);
  });

  it("says what Go says of an earlier connection's client", async () => {
    const around = answeredCommands(
      () =>
        ({
          resume: async () => ({ status: "done" }),
          seen: { earlierClient: "closing" },
        }) as never,
    );
    expect(
      (await around(async () => ({ snapshot: ready(false) }))).snapshot,
    ).toMatchObject({ earlierClient: "closing" });
  });

  it("says that Go stopped restarting the connection", async () => {
    const around = answeredCommands(
      () =>
        ({
          resume: async () => ({ status: "done" }),
          seen: { keepsStopping: true },
        }) as never,
    );
    expect(
      (await around(async () => ({ snapshot: ready(false) }))).snapshot,
    ).toMatchObject({ keepsStopping: true });
  });

  it.each([
    [undefined, "checking"],
    ["waiting", "waiting"],
  ])("says over a file mark what Go does (%s)", async (folder, shown) => {
    const around = answeredCommands(
      () =>
        ({
          resume: async () => ({ status: "done" }),
          seen: folder === undefined ? undefined : { folder },
        }) as never,
    );
    expect(
      (await around(async () => ({ snapshot: ready(true) }))).snapshot,
    ).toMatchObject({ folderCheck: shown });
  });
});
