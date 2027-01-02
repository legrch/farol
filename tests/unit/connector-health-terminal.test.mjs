import { admissionFixture, openAuthority } from "../support/desktop-admission";
import { createConfigurationConnector } from "../../apps/desktop/computer/connector/command/commands";
import { connectorHealth } from "../../apps/desktop/computer/connector/status/health.ts";
import { connectorHost } from "../support/connector-host.ts";
import { expect, it, vi } from "vitest";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../fixtures/guided-onboarding";
import { ProductConfigurationResultSchema } from "../../apps/desktop/ipc/configuration/contract.ts";

// Call the actual imported handler and supervisor with scripted mechanics.
// These partial JS ports exercise health only; no native child, tunnel,
// state writer or provider is reached by this regression fixture.
const generation = "a".repeat(64);
const samples = { cycles: "12", errors: "1", lastSuccessMillis: "123456789" };
const healthy = {
  healthy: true,
  polling: { runtimeGeneration: generation, samples },
};
function harness(found) {
  const snapshot = {
    status: "ready",
    settings: {
      ...guidedSettingsFixture(),
      computer: { ...guidedSettingsFixture().computer, generation: 7 },
      connectors: {
        secureMcp: {
          ...guidedSettingsFixture().connectors.secureMcp,
          generation: 3,
          runtime: {
            ...guidedSettingsFixture().connectors.secureMcp.runtime,
            state: "ready",
            buildId: fixtureBuildId,
            computerGeneration: 7,
            connectorGeneration: 3,
            runtimeGeneration: generation,
          },
        },
      },
    },
  };
  const context = {
    operationsStore: () => ({ record() {} }),
    command: { kind: "connector.check-health" },
    secureMcpConnectorRuntime: {
      check: vi.fn(async () => found),
      getTunnelObservation: vi.fn(() => null),
      isRunning: vi.fn(() => true),
    },
    desktopGoCore: {
      backendAvailable: true,
      // Nothing asks Go for more: it follows a failed check up itself.
      connection: { signal: vi.fn(async () => ({ status: "done" })) },
      currentComputerConnectorBinding: () => ({ runtimeId: "runtime" }),
      observeComputerConnectorPolling: vi.fn(async (read) => ({
        binding: {
          buildId: fixtureBuildId,
          profileId: "profile",
          backendGeneration: "backend-generation",
          runtimeId: "runtime",
          connectorGeneration: "3",
        },
        state: "recent",
        observedAtMillis: "123456790",
        ...read,
      })),
    },
    connectorTaskAdmission: false,
    configuration: { snapshot: vi.fn(() => snapshot) },
    buildIdentity: { buildId: fixtureBuildId },
    configurationFailure: (error) => {
      // The host branch uses a deliberately partial snapshot double. Validate
      // its outgoing error against the real contract with a valid error snapshot.
      const result = ProductConfigurationResultSchema.parse({
        ok: false,
        error,
        snapshot: { status: "error", error: "SETTINGS_READ_FAILED" },
      });
      return { ok: result.ok, error: result.error };
    },
  };
  // The branch calls the supervisor's observer under the name main.ts binds.
  context.observedConnectorHealth = connectorHealth(
    connectorHost(context),
  ).observedConnectorHealth;
  const ports = admissionFixture(context);
  const handler = createConfigurationConnector({
    ...ports,
    authority: openAuthority(),
    configuration: () => context.configuration,
    secureMcpConnectorRuntime: () => context.secureMcpConnectorRuntime,
    desktopGoCore: () => context.desktopGoCore,
    buildIdentity: () => context.buildIdentity,
  });
  const handle = () =>
    handler.configureAdmittedConnector({
      kind: "connector.check-health",
    });
  return { handle, context, snapshot };
}

// What Go judged is shown in its own code, and nothing more is asked.
it.each([
  [false, "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"],
  [false, "CONNECTOR_TUNNEL_EXITED"],
  [false, "CONNECTOR_DOCTOR_FAILED"],
  [null, "CONNECTOR_APP_VERIFICATION_NOT_READY"],
  [null, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"],
  [null, "SETTINGS_UNAVAILABLE"],
])("shows Go's answer %s %s", async (healthy, code) => {
  const h = harness({ healthy, code });
  expect(await h.handle()).toEqual({ ok: false, error: code });
  expect(
    h.context.secureMcpConnectorRuntime.check,
  ).toHaveBeenCalledExactlyOnceWith(generation);
  expect(h.context.desktopGoCore.connection.signal).not.toHaveBeenCalled();
  expect(h.context.connectorTaskAdmission).toBe(false);
  expect(
    h.context.desktopGoCore.observeComputerConnectorPolling,
  ).not.toHaveBeenCalled();
});

it.each([
  ["a check that was never taken", null, undefined],
  ["a code this window does not know", null, "connector_unavailable"],
])("reads %s as no evidence", async (_name, healthy, code) => {
  const h = harness({ healthy, ...(code ? { code } : {}) });
  expect(await h.handle()).toEqual({
    ok: false,
    error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
  });
});

it("never reads a lost answer as healthy", async () => {
  const h = harness({ healthy: false, code: "response_timeout" });
  expect(await h.handle()).toEqual({
    ok: false,
    error: "CONNECTOR_DOCTOR_FAILED",
  });
});

it("asks Go about a runtime the window does not show either", async () => {
  const h = harness({
    healthy: null,
    code: "CONNECTOR_APP_VERIFICATION_NOT_READY",
  });
  h.snapshot.settings.connectors.secureMcp.runtime = null;
  expect(await h.handle()).toEqual({
    ok: false,
    error: "CONNECTOR_APP_VERIFICATION_NOT_READY",
  });
  expect(
    h.context.secureMcpConnectorRuntime.check,
  ).toHaveBeenCalledExactlyOnceWith("");
});

it("hands the samples of a healthy check on, once", async () => {
  const h = harness(healthy);
  expect(await h.handle()).toMatchObject({
    ok: true,
    evidence: {
      kind: "connector.polling",
      runtimeGeneration: generation,
      connectorGeneration: "3",
      computerGeneration: 7,
      buildId: fixtureBuildId,
    },
  });
  expect(h.context.desktopGoCore.connection.signal).not.toHaveBeenCalled();
  expect(
    h.context.desktopGoCore.observeComputerConnectorPolling,
  ).toHaveBeenCalledExactlyOnceWith(samples);
});

// Between Go's answer and the window the session may end or be replaced.
it.each([
  [
    "a late exit",
    (h) =>
      h.context.secureMcpConnectorRuntime.getTunnelObservation.mockReturnValue({
        state: "exited",
        runtimeGeneration: generation,
      }),
  ],
  [
    "a stopped tunnel",
    (h) => h.context.secureMcpConnectorRuntime.isRunning.mockReturnValue(false),
  ],
  [
    "another runtime",
    (h) => {
      const { secureMcp } = h.snapshot.settings.connectors;
      secureMcp.runtime = {
        ...secureMcp.runtime,
        runtimeGeneration: "b".repeat(64),
      };
    },
  ],
])("shows no healthy check over %s", async (_name, change) => {
  const h = harness(healthy);
  h.context.secureMcpConnectorRuntime.check.mockImplementation(async () => {
    change(h);
    return healthy;
  });
  expect(await h.handle()).toEqual({
    ok: false,
    error: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
  });
  expect(
    h.context.desktopGoCore.observeComputerConnectorPolling,
  ).not.toHaveBeenCalled();
});
