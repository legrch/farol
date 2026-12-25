import { describe, expect, it, vi } from "vitest";
import { validate } from "../bridge/wire";
import {
  answeredCommands,
  countedRestarts,
  startConnectorResume,
} from "./launch";
import { createConnectorStops } from "./stops";
import { settings } from "../../../tests/renderer/fixture";
import type { ProductConfigurationSnapshot } from "../../../src/pkg/product-settings/contract";

// The desktop's two words to Go about a launch and an answered command, over a
// scripted connection. No core or process.
function harness(
  status: "done" | "refused" | "unknown" = "done",
  outcome?: string,
) {
  const resume = vi.fn(async () => ({
    status,
    ...(outcome ? { answer: { outcome } } : {}),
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
      settled: true,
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
      [{ kind: "launch", launch: { ...h.ports.launch, settled: false } }],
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

  it("can say that this core takes the place of a lost one", async () => {
    const h = harness("done", "started");
    h.ports.launch.previousRunClean = false;
    h.ports.replaced = { ran: true };
    h.ports.restarts = [{ atMillis: "1" }];
    await h.run();
    const { restarts } = h.ports;
    const launch = { ...h.ports.launch, successor: true, restarts };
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
      settled: false,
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
