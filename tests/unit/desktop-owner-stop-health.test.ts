import { expect, it, vi } from "vitest";
import { ConnectorHostBridge } from "../../apps/desktop/bridge/computer/connector";
import type {
  ComputerConnectorHealthState,
  ComputerConnectorSession,
  Json,
  Outcome,
} from "../../apps/desktop/bridge/wire";

// Protocol doubles only. No real endpoint, native drain or installed acceptance.
const context = { profileId: "profile", backendGeneration: "backend" };
const binding = {
  ...context,
  buildId: "build",
  runtimeId: "runtime",
  connectorGeneration: "1",
};
const stopped = (): ComputerConnectorHealthState => ({
  binding,
  expectedInstanceId: "runtime",
  state: "stopped",
  reason: "owner_stopped",
  localReady: false,
  observedAtMillis: "200000",
  validUntilMillis: "245000",
});
const byOwner: ComputerConnectorSession = {
  binding,
  open: false,
  ended: "owner",
};
function deferred() {
  let resolve!: (value: Outcome) => void;
  const promise = new Promise<Outcome>((r) => {
    resolve = r;
  });
  return { promise, resolve };
}
function fixture(session: ComputerConnectorSession = byOwner) {
  const shown: { session: ComputerConnectorSession | undefined } = {
    session,
  };
  const request = vi.fn(
    async (
      _method: string,
      _body: Json,
      options: { id?: string; operationId?: string } = {},
    ): Promise<Outcome> => ({
      requestId: options.id!,
      context,
      status: "ok",
      data: stopped() as unknown as Json,
    }),
  );
  return {
    request,
    shown,
    host: new ConnectorHostBridge(
      { request },
      context,
      "build",
      () => shown.session,
    ),
  };
}

it("observes the session the owner's Stop closed through a read-only Go request", async () => {
  const { host, request } = fixture();
  const original = host.ownerStoppedBinding!;
  expect(original).toEqual(binding);
  const result = await host.observeOwnerStoppedHealth(original);
  expect(result).toEqual(stopped());
  expect(Object.isFrozen(result.binding)).toBe(true);
  expect(host.currentBinding).toBeUndefined();
  expect(request.mock.calls[0]![0]).toBe("computer.connector.health");
  expect(request.mock.calls[0]![1]).toEqual({
    binding,
    expectedInstanceId: "runtime",
  });
  expect(request.mock.calls[0]![2]).not.toHaveProperty("operationId");
  await expect(
    host.observeOwnerStoppedHealth({ ...original }),
  ).rejects.toMatchObject({ code: "connector_health_unavailable" });
  expect(request).toHaveBeenCalledTimes(1);
});

it.each([
  ["no session", undefined],
  ["an open session", { binding, open: true }],
  ["a quit", { binding, open: false, ended: "quit" }],
  ["an update", { binding, open: false, ended: "update" }],
  ["a change", { binding, open: false, ended: "change" }],
  ["a lost session", { binding, open: false, ended: "lost" }],
  ["an end Go did not name", { binding, open: false }],
  [
    "another build",
    { binding: { ...binding, buildId: "other" }, open: false, ended: "owner" },
  ],
] as const)(
  "does not infer the owner's stop from %s",
  async (_name, session) => {
    const { host, shown, request } = fixture();
    shown.session = session as ComputerConnectorSession | undefined;
    expect(host.ownerStoppedBinding).toBeUndefined();
    await expect(host.observeOwnerStoppedHealth(binding)).rejects.toMatchObject(
      { code: "connector_health_unavailable" },
    );
    expect(request).not.toHaveBeenCalled();
  },
);

it.each([
  ["positive state", { state: "recent_transport" }],
  ["reason", { reason: "recent_poll_success" }],
  ["ready", { localReady: true }],
  ["poll", { lastPollSuccessMillis: "199000" }],
  ["upload", { lastResponseAcceptedMillis: "199000" }],
  ["retry", { nextRetryMillis: "201000" }],
  ["sample", { sampleAtMillis: "200000" }],
  ["missing time", { observedAtMillis: undefined }],
  ["missing deadline", { validUntilMillis: undefined }],
  ["instance", { expectedInstanceId: "foreign" }],
  ["binding", { binding: { ...binding, backendGeneration: "foreign" } }],
] as const)(
  "refuses contradictory or crossed retired health: %s",
  async (_name, change) => {
    const { host, request } = fixture();
    const closed = host.ownerStoppedBinding!;
    request.mockImplementationOnce(async (_m, _b, o) => ({
      requestId: o!.id!,
      context,
      status: "ok",
      data: { ...stopped(), ...change } as unknown as Json,
    }));
    await expect(host.observeOwnerStoppedHealth(closed)).rejects.toMatchObject({
      state: "unknown",
    });
    expect(host.currentBinding).toBeUndefined();
  },
);

it.each(["request", "operation", "context"] as const)(
  "refuses crossed negative outcome %s",
  async (mode) => {
    const { host, request } = fixture();
    const closed = host.ownerStoppedBinding!;
    request.mockImplementationOnce(async (_m, _b, o) => ({
      requestId: mode === "request" ? "foreign" : o!.id!,
      ...(mode === "operation" ? { operationId: "effect" } : {}),
      context:
        mode === "context" ? { ...context, profileId: "foreign" } : context,
      status: "ok",
      data: stopped() as unknown as Json,
    }));
    await expect(host.observeOwnerStoppedHealth(closed)).rejects.toMatchObject({
      code: "crossed_connector_health",
    });
  },
);

it.each([
  ["a new session", { binding: { ...binding, runtimeId: "next" }, open: true }],
  ["a lost core", undefined],
] as const)("a late stopped read cannot survive %s", async (_name, next) => {
  const { host, shown, request } = fixture();
  const closed = host.ownerStoppedBinding!;
  const late = deferred();
  request.mockImplementationOnce(async () => late.promise);
  const reading = host.observeOwnerStoppedHealth(closed);
  const options = request.mock.calls.at(-1)![2]!;
  shown.session = next;
  expect(host.ownerStoppedBinding).toBeUndefined();
  late.resolve({
    requestId: options.id!,
    context,
    status: "ok",
    data: stopped() as unknown as Json,
  });
  await expect(reading).rejects.toMatchObject({
    code: "connector_health_unavailable",
  });
});
