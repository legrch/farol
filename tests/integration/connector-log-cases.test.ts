// What the desktop reports to the operations log about the connector, recorded
// for Go to replay (`tests/integration/log`): the log owner makes from these
// reports the rows of `tests/fixtures/connector-log-cases.json`, which its own
// connector writer makes too. The real observer, recorder and store run; only
// the pipe to the log is a fake.
import { describe, expect, it } from "vitest";

import { drainComputerConnector } from "../../apps/desktop/connector/drain";
import { passiveHealthObserver } from "../../apps/desktop/operations/health";
import { observeOperation } from "../../apps/desktop/operations/observe";
import { OperationsStore } from "../../apps/desktop/operations/store";
import type { OperationMetadata } from "../../apps/desktop/renderer/operations-contract";
import { expectGoldenTable } from "../support/golden";

type Sample = Readonly<{ runtime: string; state: string }>;
type Report = Readonly<{
  durationMs: number;
  lifecycle?: Readonly<{ id: string; phase: string }>;
}>;
type Case = Readonly<{ name: string; reports: readonly Report[] }>;

/** What one run of the store appends, with its identities and times fixed. */
async function reported(
  run: (store: OperationsStore) => Promise<unknown>,
): Promise<readonly Report[]> {
  const reports: Report[] = [];
  const store = new OperationsStore(
    () => ({
      request: async (method, body) => {
        const sent = (body as { entries?: { event: Report }[] }).entries;
        reports.push(...(sent ?? []).map(({ event }) => event));
        return {
          status: "ok",
          data:
            method === "operation.log.append"
              ? { entries: (sent ?? []).map(() => "kept"), saved: true }
              : { saved: true, drained: true },
        } as never;
      },
    }),
    () => 1792670400000,
  );
  await run(store);
  expect(await store.shutdown(5000)).toBe(true);
  return reports.map((report) => ({
    ...report,
    durationMs: 0,
    ...(report.lifecycle
      ? {
          lifecycle: {
            ...report.lifecycle,
            id: "00000000-0000-4000-8000-000000000001",
          },
        }
      : {}),
  }));
}

const settle = () => new Promise((resolve) => setImmediate(resolve));

async function observed(
  name: string,
  source: OperationMetadata["source"],
  kind: OperationMetadata["kind"],
  action: () => Promise<unknown>,
): Promise<Case> {
  const reports = await reported(async (store) => {
    await observeOperation(store, { source, kind, target: {} }, action).catch(
      () => undefined,
    );
    await settle();
  });
  return { name, reports };
}

// Every code a start, a repair or a stop of the connector answers.
const codes = [
  "AUTHORITY_CHANGE_IN_PROGRESS",
  "CONNECTOR_ADMISSION_WITHDRAWN",
  "CONNECTOR_ALREADY_RUNNING",
  "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
  "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
  "CONNECTOR_CONFIGURE_FAILED",
  "CONNECTOR_CREDENTIAL_MISSING",
  "CONNECTOR_CREDENTIAL_REQUIRED",
  "CONNECTOR_CREDENTIAL_STORE_FAILED",
  "CONNECTOR_DOCTOR_FAILED",
  "CONNECTOR_DOCTOR_OUTCOME_UNKNOWN",
  "CONNECTOR_RECOVERY_AUTHORITY_UNAVAILABLE",
  "CONNECTOR_RECOVERY_PENDING_OPERATION",
  "CONNECTOR_RECOVERY_UNAVAILABLE",
  "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
  "CONNECTOR_RUNTIME_UNREACHABLE",
  "CONNECTOR_START_FAILED",
  "CONNECTOR_STOP_REQUIRED",
  "CONNECTOR_STOP_UNCONFIRMED",
  "CONNECTOR_UPDATE_DRAINED",
  "CONNECTOR_WORKSPACE_LIMIT",
  "CONNECTOR_WORKSPACE_REQUIRED",
  "SETTINGS_INPUT_INVALID",
  "SETTINGS_UNAVAILABLE",
  "SETTINGS_WRITE_FAILED",
  "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE",
  "TUNNEL_CLIENT_EXECUTABLE_UNSAFE",
  "TUNNEL_CLIENT_INCOMPATIBLE",
  "TUNNEL_CLIENT_PROBE_FAILED",
  "TUNNEL_CLIENT_SELECTION_INVALID",
  "NOT_A_CODE_OF_ANY_LIST",
];

const refused = (error: string, outcome?: "known" | "unknown") => async () => ({
  ok: false,
  error,
  ...(outcome ? { connectorAttempt: { outcome } } : {}),
});

/** The one ordered drain of a stop, failing where the lifecycle would not. */
const drain = (failure: string | null) => () =>
  drainComputerConnector({
    beginStop: async () => {},
    startInFlight: null,
    waitForMcpStop: async () => {},
    stopConnector: async () => {},
    withdrawOwner: async () => {},
    confirmStop: async () => {
      if (failure) throw new Error(failure);
    },
  });

async function cases(): Promise<Case[]> {
  const rows: Case[] = [];
  for (const [source, kind] of [
    ["You", "connection.start"],
    ["Setup", "connection.start"],
    ["You", "connection.repair"],
  ] as const)
    rows.push(
      await observed(`${source} ${kind} done`, source, kind, async () => ({
        ok: true,
        evidence: { kind: "connector.runtime", state: "ready" },
      })),
    );
  for (const code of codes)
    rows.push(
      await observed(
        `start answers ${code}`,
        "You",
        "connection.start",
        refused(code),
      ),
    );
  for (const code of [
    "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    "CONNECTOR_START_FAILED",
  ])
    rows.push(
      await observed(
        `a lost open answers ${code}`,
        "You",
        "connection.start",
        refused(code, "unknown"),
      ),
    );
  rows.push(
    await observed(
      "a refused open is a known end",
      "You",
      "connection.start",
      refused("CONNECTOR_START_FAILED", "known"),
    ),
    await observed(
      "a start that gives no answer",
      "Setup",
      "connection.start",
      async () => {
        throw new Error("boom");
      },
    ),
    await observed("a stop done", "You", "connection.stop", drain(null)),
    await observed(
      "a stop unconfirmed",
      "You",
      "connection.stop",
      drain("CONNECTOR_STOP_UNCONFIRMED"),
    ),
  );
  for (const [name, value] of [
    ["healthy", true],
    ["failed", false],
    ["not taken", null],
  ] as const)
    rows.push(
      await observed(
        `an asked health check: ${name}`,
        "Setup",
        "connection.health",
        async () => value,
      ),
    );
  // The passive checks: a row for each change of one connector's health. An
  // empty state is a check that took no sample.
  const samples: Sample[] = [
    "a healthy",
    "a failed",
    "a failed",
    "a ",
    "a unknown",
    "a healthy",
    "a healthy",
    "a failed",
    "b healthy",
    "b unknown",
    "c failed",
  ].map((sample) => {
    const [runtime = "", state = ""] = sample.split(" ");
    return { runtime, state };
  });
  const connectors = new Map<string, object>();
  rows.push({
    name: "passive health changes",
    reports: await reported(async (store) => {
      const observe = passiveHealthObserver<object>(store);
      for (const { runtime, state } of samples) {
        const connector = connectors.get(runtime) ?? {};
        connectors.set(runtime, connector);
        await observe(
          connector,
          async () => {
            if (state === "unknown") throw new Error("unreadable");
            return state === "" ? null : state === "healthy";
          },
          () => true,
        ).catch(() => undefined);
      }
    }),
  });
  return rows;
}

describe("the connector's reports to the operations log", () => {
  it("are the recorded ones", async () => {
    expectGoldenTable(
      "connector-log-reports",
      "farol.connector-log-reports/1",
      await cases(),
    );
  });
});
