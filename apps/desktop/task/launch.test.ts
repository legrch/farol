import { describe, expect, it, vi } from "vitest";
import { remoteOwner } from "../../../tests/support/tasks";
import { createCodexContextController } from "../provider/context";
import { computerConnectorAdmission } from "../recovery/fence";
import { createContextHost, type ContextHostPorts } from "./context";
import { startEngineContext } from "./launch";

// What a start does with the context store, over the real context host. The fence
// is behind Go's launch root and the store behind the connection to Go: both are
// fakes that only count.

async function launch(
  observed: () => Promise<{ fenced: boolean }> | null = async () => ({
    fenced: false,
  }),
) {
  const observeLaunch = vi.fn(observed);
  const restore = vi.fn(async () => ({
    status: "done",
    value: { views: [], status: "reconciled", unresolved: 0 },
  }));
  const connectContextSession = vi.fn(() => ({
    poll: async () => undefined,
    open: async () => ({ status: "done", value: null }),
    restore,
  }));
  const contextHost = createContextHost({
    contextOwnerId: "owner",
    contextProviderProfileId: "profile",
    contextModel: "model",
    owner: remoteOwner().owner,
    tasksLoaded: () => true,
    publishTasksState: () => undefined,
    connectContextSession,
    observeLaunch,
    createCodexContextController,
  } as unknown as ContextHostPorts);
  await startEngineContext({ contextHost }, () => undefined);
  return {
    contextHost,
    connectContextSession,
    observeLaunch,
    restore,
  };
}

describe("what a start does with the context of an earlier version", () => {
  it("leaves the store alone where no fence stands", async () => {
    const started = await launch();

    // Without the connection Go opens no context store: what an earlier build
    // left there is neither read nor written.
    expect(started.connectContextSession).not.toHaveBeenCalled();
    // No record stands, so the Computer connector may start.
    const recovery = started.contextHost.recovery.get();
    expect(recovery).toEqual({ status: "untouched" });
    expect(computerConnectorAdmission(recovery)).toEqual({ admissible: true });
  });

  it.each([
    ["stands", async () => ({ fenced: true })],
    ["cannot be asked about", () => Promise.reject(new Error("lost"))],
    ["has no core to ask", () => null],
  ])("reconciles a fence whose record %s", async (_name, observed) => {
    const started = await launch(observed);

    expect(started.restore).toHaveBeenCalledOnce();
    expect(started.contextHost.recovery.get()).toEqual({
      status: "reconciled",
      unresolved: 0,
    });
  });

  it("opens a store it left alone once, for the tasks closed later", async () => {
    const started = await launch();

    const answers = await Promise.all([
      started.contextHost.contextOfClosedTask(),
      started.contextHost.contextOfClosedTask(),
    ]);

    expect(answers[0]).not.toBeNull();
    expect(answers[1]).toBe(answers[0]);
    expect(started.connectContextSession).toHaveBeenCalledOnce();
    // Nothing was reconciled: only the closed task's context is touched.
    expect(started.restore).not.toHaveBeenCalled();
  });
});
