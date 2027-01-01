import { describe, expect, it, vi } from "vitest";
import { createConfigurationRequest } from "./request";

const failure = (error: string) => ({ ok: false, error }) as never;

function harness() {
  const state = { closed: false, leaving: false, ready: true, counted: 0 };
  const run = vi.fn(async () => ({ ok: true }) as never);
  const deliver = vi.fn((_kind: string, result: unknown) => result as never);
  const { configureNewProductRequest } = createConfigurationRequest({
    configuration: () => (state.ready ? {} : null),
    desktopAdmission: {
      closed: () => state.closed || state.leaving,
      leaving: () => state.leaving,
      withConfigurationRequest: async (work) => {
        state.counted += 1;
        try {
          return await work();
        } finally {
          state.counted -= 1;
        }
      },
    },
    configurationFailure: failure,
    configureAdmittedProduct: run,
    deliverConfigurationReply: deliver,
  });
  return { state, run, deliver, ask: configureNewProductRequest };
}

describe("one Settings request", () => {
  it("is refused by a closed desktop before it is counted or parsed", async () => {
    const h = harness();
    h.state.closed = true;
    await expect(h.ask({})).resolves.toEqual({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(h.run).not.toHaveBeenCalled();
  });

  it("lets a Discard that never began be asked again", async () => {
    const h = harness();
    const operationId = "11111111-1111-4111-8111-111111111111";
    for (const change of [
      { closed: true },
      { leaving: true },
      { ready: false },
    ]) {
      Object.assign(
        h.state,
        { closed: false, leaving: false, ready: true },
        change,
      );
      await expect(
        h.ask({ kind: "chatgpt.cancel-readonly-task", operationId }),
      ).resolves.toMatchObject({
        ok: false,
        discard: { operationId, next: "again" },
      });
    }
    expect(h.run).not.toHaveBeenCalled();
  });

  it("is refused without settings and with an unknown command", async () => {
    const h = harness();
    await expect(h.ask({ kind: "x" })).resolves.toEqual({
      ok: false,
      error: "SETTINGS_INPUT_INVALID",
    });
    h.state.ready = false;
    await expect(h.ask({ kind: "model.rollback" })).resolves.toEqual({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(h.run).not.toHaveBeenCalled();
  });

  it("refuses the removed task route setup like any unknown command", async () => {
    const h = harness();
    await expect(
      h.ask({
        kind: "host.configure-codex-tasks",
        socketPath: "/fixture/codex.sock",
        expectedCodexHome: "/fixture/codex-home",
        workspaceId: "00000000-0000-4000-8000-000000000002",
        projectId: "00000000-0000-4000-8000-000000000003",
        projectRoot: "/fixture/project",
        sandbox: "read-only",
        approvalPolicy: "on-request",
      }),
    ).resolves.toEqual({ ok: false, error: "SETTINGS_INPUT_INVALID" });
    expect(h.run).not.toHaveBeenCalled();
    expect(h.deliver).not.toHaveBeenCalled();
  });

  it("runs once while it is counted, and publishes its reply", async () => {
    const h = harness();
    h.run.mockImplementation(async () => {
      expect(h.state.counted).toBe(1);
      return { ok: true } as never;
    });
    await expect(h.ask({ kind: "model.rollback" })).resolves.toEqual({
      ok: true,
    });
    expect(h.run).toHaveBeenCalledTimes(1);
    expect(h.deliver).toHaveBeenCalledWith("model.rollback", { ok: true });
    expect(h.state.counted).toBe(0);
  });

  it("publishes no reply of a browser that is only shown", async () => {
    const h = harness();
    await h.ask({ kind: "chatgpt.present-browser" });
    expect(h.run).toHaveBeenCalledTimes(1);
    expect(h.deliver).not.toHaveBeenCalled();
  });

  it("runs a support export without settings and as no request anything waits for", async () => {
    const h = harness();
    h.state.ready = false;
    h.run.mockImplementation(async () => {
      expect(h.state.counted).toBe(0);
      return { ok: true } as never;
    });
    await expect(h.ask({ kind: "support.export" })).resolves.toEqual({
      ok: true,
    });
    expect(h.deliver).toHaveBeenCalledWith("support.export", { ok: true });

    // Without an engine too, where any other command is refused.
    h.state.closed = true;
    await expect(h.ask({ kind: "support.export" })).resolves.toEqual({
      ok: true,
    });
    await expect(h.ask({ kind: "model.rollback" })).resolves.toMatchObject({
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    h.state.leaving = true;
    await expect(h.ask({ kind: "support.export" })).resolves.toMatchObject({
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(h.run).toHaveBeenCalledTimes(2);
  });
});
