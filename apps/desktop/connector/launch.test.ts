import { describe, expect, it, vi } from "vitest";
import { validate } from "../bridge/wire";
import { answeredCommands, startConnectorResume } from "./launch";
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
  const stages: string[] = [];
  const events: string[] = [];
  const ports = {
    connection: (): { resume: typeof resume; seen?: never } | null => ({
      resume,
    }),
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
  return { ports, resume, stages, events, run };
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
    Object.assign(h.ports.launch, {
      previousRunClean: false,
      successor: true,
    });
    await h.run();
    expect(h.resume.mock.calls).toEqual([
      [{ kind: "launch", launch: h.ports.launch }],
    ]);
    expect(
      validate("ComputerResumeSignal", {
        kind: "launch",
        launch: h.ports.launch,
      }),
    ).toBe(true);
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
