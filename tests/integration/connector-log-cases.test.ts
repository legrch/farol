// The rows the desktop writes into the operations log about the connector,
// recorded as golden rows that Go replays (`tests/integration/log`): the same
// kinds, sources, outcomes, codes and lifecycle phases. The real observer,
// recorder and store run; only the pipe to the log is a fake.
import { describe, expect, it } from "vitest";

import { drainComputerConnector } from "../../apps/desktop/connector/drain";
import { passiveHealthObserver } from "../../apps/desktop/operations/health";
import { observeOperation } from "../../apps/desktop/operations/observe";
import { OperationsStore } from "../../apps/desktop/operations/store";
import type {
  OperationEntry,
  OperationMetadata,
} from "../../apps/desktop/renderer/operations-contract";
import { expectGoldenTable } from "../support/golden";

/** The end of an operation as the Go port is told it. */
type End = Readonly<{ code: string; lost: boolean }>;
type Row = Readonly<{
  source: string;
  kind: string;
  outcome: string;
  code: string | null;
  phase: string | null;
}>;
type Sample = Readonly<{ runtime: string; state: string }>;
type Case = Readonly<{
  name: string;
  operation?: Readonly<{ source: string; kind: string }>;
  end?: End;
  samples?: readonly Sample[];
  rows: readonly Row[];
}>;

/** What one run of the store appends, without its identities and times. */
async function written(
  run: (store: OperationsStore) => Promise<unknown>,
): Promise<readonly Row[]> {
  const entries: OperationEntry[] = [];
  const store = new OperationsStore(() => ({
    request: async (method, body) => {
      const sent = (body as { entries?: { entry: OperationEntry }[] }).entries;
      entries.push(...(sent ?? []).map(({ entry }) => entry));
      return {
        status: "ok",
        data:
          method === "operation.log.append"
            ? { entries: (sent ?? []).map(() => "kept"), saved: true }
            : { saved: true, drained: true },
      } as never;
    },
  }));
  await run(store);
  expect(await store.shutdown(5000)).toBe(true);
  return entries.map((entry) => ({
    source: entry.source,
    kind: entry.kind,
    outcome: entry.outcome,
    code: entry.code,
    phase: entry.lifecycle?.phase ?? null,
  }));
}

const settle = () => new Promise((resolve) => setImmediate(resolve));

async function observed(
  name: string,
  source: OperationMetadata["source"],
  kind: OperationMetadata["kind"],
  action: () => Promise<unknown>,
  end: End,
): Promise<Case> {
  const rows = await written(async (store) => {
    await observeOperation(store, { source, kind, target: {} }, action).catch(
      () => undefined,
    );
    await settle();
  });
  return { name, operation: { source, kind }, end, rows };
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
  const done = { code: "", lost: false };
  for (const [source, kind] of [
    ["You", "connection.start"],
    ["Setup", "connection.start"],
    ["You", "connection.repair"],
  ] as const)
    rows.push(
      await observed(
        `${source} ${kind} done`,
        source,
        kind,
        async () => ({
          ok: true,
          evidence: { kind: "connector.runtime", state: "ready" },
        }),
        done,
      ),
    );
  for (const code of codes)
    rows.push(
      await observed(
        `start answers ${code}`,
        "You",
        "connection.start",
        refused(code),
        { code, lost: false },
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
        { code, lost: true },
      ),
    );
  rows.push(
    await observed(
      "a refused open is a known end",
      "You",
      "connection.start",
      refused("CONNECTOR_START_FAILED", "known"),
      { code: "CONNECTOR_START_FAILED", lost: false },
    ),
    await observed(
      "a start that gives no answer",
      "Setup",
      "connection.start",
      async () => {
        throw new Error("boom");
      },
      { code: "OPERATION_OUTCOME_UNKNOWN", lost: false },
    ),
    await observed("a stop done", "You", "connection.stop", drain(null), done),
    await observed(
      "a stop unconfirmed",
      "You",
      "connection.stop",
      drain("CONNECTOR_STOP_UNCONFIRMED"),
      { code: "CONNECTOR_STOP_UNCONFIRMED", lost: true },
    ),
  );
  for (const [name, value, code] of [
    ["healthy", true, ""],
    ["failed", false, "CONNECTION_HEALTH_FAILED"],
    ["not taken", null, "OPERATION_OUTCOME_UNKNOWN"],
  ] as const)
    rows.push(
      await observed(
        `an asked health check: ${name}`,
        "Setup",
        "connection.health",
        async () => value,
        { code, lost: false },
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
    samples,
    rows: await written(async (store) => {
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

describe("the connector's rows of the operations log", () => {
  it("are the recorded ones", async () => {
    expectGoldenTable(
      "connector-log-cases",
      "farol.connector-log-cases/1",
      await cases(),
    );
  });
});
