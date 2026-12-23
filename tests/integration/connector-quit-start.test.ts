import {
  createConfigurationConnector,
  type ConfigurationConnectorPorts,
  type ConnectorSetupCommand,
} from "../../apps/desktop/configuration/connector";
import { admissionFixture } from "../support/desktop-admission";
import vm from "node:vm";
import { afterEach, expect, it, vi } from "vitest";
import { goCoreQuitClosers } from "../../apps/desktop/go-core-quit-closers";
import { collectFromContext } from "../support/quit-collect";
import { createCell } from "../../apps/desktop/host/cell";
import { createQuitDrain } from "../../apps/desktop/quit/drain";

// The real Quit collection over a start still in flight, with a scripted Go and
// controlled time. No Electron, provider, process or profile evidence is claimed.
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((yes) => (resolve = yes));
  return { promise, resolve };
}
afterEach(() => vi.useRealTimers());

function fixture(startupAdmission = false) {
  vi.useFakeTimers();
  vi.setSystemTime(1_000_000);
  const pending = deferred<void>();
  // Go answers no Stop while the start never settles.
  const stop = vi.fn(
    (_kind: string, _deadlineAt: number) => new Promise<never>(() => {}),
  );
  const core = {
    connection: { seen: undefined, stop },
    close: vi.fn(async () => {}),
  };
  const context = vm.createContext(
    admissionFixture({
      Date,
      setTimeout,
      clearTimeout,
      goCoreQuitClosers,
      connectorStartInFlight: null,
      startupConnectionChecking: startupAdmission,
      CONNECTOR_START_QUIT_BUDGET_MS: 8_000,
      desktopGoCore: core,
      bridge: {
        relay: createCell<unknown>(null),
      },
      installedUpdates: { close: async () => {} },
      pendingChatGptAttachmentTask: null,
      activeCodexAgentCheck: null,
      activeProductAgentSession: null,
      persistedProductAgentExpiry: null,
      hostCheckClients: [],
      modelLifecycle: null,
      contextHost: { routeB: createCell<unknown>(null) },
      disposeChatGptRoutes() {},
      disposeTaskViews() {},
      stopRuntime() {},
    }),
  );
  const start = vi.fn(() => pending.promise);
  // As the connector commands keep it while Go's start is under way.
  const originalStart = startupAdmission
    ? Promise.resolve()
    : (context.connectorStartInFlight = start());
  const actualCollect = collectFromContext(context);
  const collectOnce = vi.fn(actualCollect);
  const record = vi.fn(async () => {});
  const quit = vi.fn();
  const drain = createQuitDrain({
    deadlineMs: 60_000,
    recordReserveMs: 2_000,
    collect: collectOnce,
    record,
    quit,
  });
  return {
    drain,
    record,
    quit,
    collectOnce,
    start,
    originalStart,
    pending,
    core,
    stop,
  };
}

it("Quit bounds a never-settling admitted start, names connector unconfirmed and closes Go core", async () => {
  const f = fixture();
  f.drain.onBeforeQuit({ preventDefault() {} });
  await vi.advanceTimersByTimeAsync(7_999);
  expect(f.quit).not.toHaveBeenCalled();
  expect(f.core.close).not.toHaveBeenCalled();
  await vi.advanceTimersByTimeAsync(1);
  expect(f.record).toHaveBeenCalledExactlyOnceWith({
    drained: false,
    unconfirmed: ["connector"],
  });
  expect(f.quit).toHaveBeenCalledOnce();
  expect(f.core.close).toHaveBeenCalledOnce();
  // A late original completion cannot re-enter the expired Stop sequence or
  // upgrade the receipt. No second Start or cleanup is dispatched.
  f.pending.resolve();
  await f.originalStart;
  await vi.advanceTimersByTimeAsync(0);
  expect(f.stop).toHaveBeenCalledExactlyOnceWith("quit", 1_008_000);
  expect(f.core.close).toHaveBeenCalledOnce();
  expect(f.record).toHaveBeenCalledOnce();
  expect(f.start).toHaveBeenCalledOnce();
});

it("re-entrant Quit during a pending start keeps one drain and replays no effect", async () => {
  const f = fixture();
  const preventDefault = vi.fn();
  f.drain.onBeforeQuit({ preventDefault });
  await vi.advanceTimersByTimeAsync(4_000);
  f.drain.onBeforeQuit({ preventDefault });
  await vi.advanceTimersByTimeAsync(4_000);
  expect(preventDefault).toHaveBeenCalledTimes(2);
  expect(f.collectOnce).toHaveBeenCalledOnce();
  expect(f.stop).toHaveBeenCalledOnce();
  expect(f.record).toHaveBeenCalledExactlyOnceWith({
    drained: false,
    unconfirmed: ["connector"],
  });
  expect(f.core.close).toHaveBeenCalledOnce();
  expect(f.quit).toHaveBeenCalledOnce();
  expect(f.start).toHaveBeenCalledOnce();
  f.drain.onBeforeQuit({ preventDefault });
  expect(preventDefault).toHaveBeenCalledTimes(2);
  expect(f.collectOnce).toHaveBeenCalledOnce();
});

it("Quit reserves Go-core budget while the startup check is still awaiting workspace admission", async () => {
  const f = fixture(true);
  f.drain.onBeforeQuit({ preventDefault() {} });
  await vi.advanceTimersByTimeAsync(8_000);
  expect(f.record).toHaveBeenCalledExactlyOnceWith({
    drained: false,
    unconfirmed: ["connector"],
  });
  expect(f.core.close).toHaveBeenCalledOnce();
  expect(f.quit).toHaveBeenCalledOnce();
  expect(f.start).not.toHaveBeenCalled();
});

it("releases configuration admission after settled Setup work even when its IPC reply is dropped", async () => {
  const work = deferred<{ ok: true }>();
  const deliverConfigurationReply = vi.fn(() => new Promise(() => {}));
  const context = admissionFixture({
    buildIdentity: () => ({ buildId: "a".repeat(64) }),
    configuration: () => ({}),
    connectorCommands: () => ({ saveAndConnect: () => work.promise }),
    deliverConfigurationReply,
  });
  // This fixture scripts only the settled command and reply port; the
  // imported wrapper still owns the real configuration request counter.
  const configure = createConfigurationConnector(
    context as unknown as ConfigurationConnectorPorts,
  ).configureSaveAndConnect;
  void configure({
    kind: "connector.save-and-connect",
    operationId: "11111111-1111-4111-8111-111111111111",
    buildId: "a".repeat(64),
    tunnelId: "fixture",
    runtimeKey: "fixture-runtime-key-000000000000",
  } satisfies ConnectorSetupCommand);
  expect(context.desktopAdmission.configurationRequests).toBe(1);
  expect(context.desktopAdmission.updateBlocker(true)).toBe(
    "UPDATE_WORK_PENDING",
  );
  work.resolve({ ok: true });
  for (let n = 0; n < 10; n += 1) await Promise.resolve();
  expect(deliverConfigurationReply).toHaveBeenCalledOnce();
  expect(context.desktopAdmission.configurationRequests).toBe(0);
  expect(context.desktopAdmission.updateBlocker(true)).toBeNull();
});
