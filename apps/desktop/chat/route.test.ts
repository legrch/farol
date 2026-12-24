import { describe, expect, it, vi } from "vitest";
import { channels } from "../../../src/pkg/ipc/channels";
import { startupRouteOptions, type StartupRoutePorts } from "./route";

function fixture(overrides: Partial<StartupRoutePorts> = {}) {
  const calls: unknown[] = [];
  const send = vi.fn();
  const ports: StartupRoutePorts = {
    homeUrl: "https://home/",
    initialUrl: "https://home/c",
    e2eOrigin: null,
    e2eLane: false,
    environment: "preview",
    window: () => ({ webContents: { send } }) as never,
    presentation: () => ({ show: false }) as never,
    embedded: () => false,
    signInSurfaceFactory: () => "factory" as never,
    signInOutcome: { set: (value) => calls.push(["outcome", value]) },
    openGeneration: { take: () => 7 },
    recordSignInOutcome: (generation, status) =>
      calls.push(["record", generation, status]),
    blocked: { record: (value) => calls.push(["blocked", value]) },
    applyLayout: () => calls.push("layout"),
    notice: { refused: () => {}, signInFailed: () => {}, left: () => {} },
    writeError: (line) => calls.push(line),
    ...overrides,
  };
  return { calls, send, options: startupRouteOptions(ports) };
}

describe("startup ChatGPT route options", () => {
  it("keeps the optional members out of an ordinary launch", () => {
    const { options } = fixture();
    expect(options).toMatchObject({
      homeUrl: "https://home/",
      initialUrl: "https://home/c",
      show: false,
    });
    for (const name of [
      "surfaceFactory",
      "taskTimeoutMs",
      "onSignInStatusDiagnostic",
    ])
      expect(name in options).toBe(false);
  });

  it("adds the embedded surface, E2E timing and Dev diagnostic", () => {
    const { options, calls } = fixture({
      embedded: () => true,
      e2eLane: true,
      e2eOrigin: "http://e2e",
      environment: "dev",
    });
    expect(options).toMatchObject({
      surfaceFactory: "factory",
      taskTimeoutMs: 5_000,
      taskPollMs: 50,
    });
    options.onSignInStatusDiagnostic!({ reason: "r" } as never);
    expect(calls).toEqual(['FAROL_SIGN_IN_OBSERVATION:{"reason":"r"}']);
  });

  it("takes the open attempt before recording its outcome", () => {
    const { options, calls } = fixture();
    options.onSignInOutcome!("signed-in" as never, "d" as never);
    options.onSignInBlocked!("b" as never);
    expect(calls).toEqual([
      ["outcome", "d"],
      ["record", 7, "signed-in"],
      ["blocked", "b"],
    ]);
  });

  it("publishes history always and load state only when embedded", () => {
    const hidden = fixture();
    hidden.options.onLoadStateChanged!("loaded" as never);
    hidden.options.onNavigationHistoryChanged!({ back: true } as never);
    expect(hidden.calls).toEqual([]);
    expect(hidden.send.mock.calls).toEqual([
      [channels.browserHistoryState, { taskId: "", back: true }],
    ]);
    const embedded = fixture({ embedded: () => true });
    embedded.options.onLoadStateChanged!("loaded" as never);
    expect(embedded.calls).toEqual(["layout"]);
    expect(embedded.send).toHaveBeenCalledWith(channels.browserRouteState, {
      state: "loaded",
    });
  });
});
