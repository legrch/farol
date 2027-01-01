import { expect, it, vi } from "vitest";
import { ConnectorHostBridge } from "./connector";
import type {
  ComputerConnectorHealthState,
  ComputerConnectorSession,
  Json,
  Outcome,
} from "../wire";
const context = { profileId: "profile", backendGeneration: "backend" };
const binding = {
  ...context,
  buildId: "build",
  runtimeId: "runtime",
  connectorGeneration: "9007199254740993",
};
function deferredOutcome() {
  let resolve!: (outcome: Outcome) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<Outcome>((resolveReply, rejectReply) => {
    resolve = resolveReply;
    reject = rejectReply;
  });
  return { promise, resolve, reject };
}
const healthSample = () => ({
  snapshotAtMillis: "200000",
  runtimeInstanceId: "instance-A",
  runtimeStartedAtMillis: "1000",
  runtimeLifecycle: "running" as const,
  runtimeLimited: false,
  live: true,
  ready: true,
  truncated: false,
});
const healthResult = () => ({
  binding,
  expectedInstanceId: "instance-A",
  sampleAtMillis: "200000",
  state: "unobserved",
  reason: "polling_missing",
  localReady: true,
  observedAtMillis: "200000",
  validUntilMillis: "245000",
});
// Go opens the session itself; the desktop holds only what Go shows of it.
function observing(shown: {
  session: { binding: typeof binding; open: boolean } | undefined;
}) {
  const request = vi.fn(
    async (
      method: string,
      _body: Json,
      options: { id?: string } = {},
    ): Promise<Outcome> => ({
      status: "ok",
      requestId: options.id!,
      context,
      data: method.endsWith("health")
        ? healthResult()
        : method.endsWith("polling")
          ? {
              binding,
              state: "recent",
              observedAtMillis: "1700000000000",
              cycles: "10",
              ageSeconds: "1",
            }
          : { binding },
    }),
  );
  return {
    request,
    host: new ConnectorHostBridge(
      { request },
      context,
      "build",
      () => shown.session,
    ),
  };
}
function fixture() {
  const shown: Parameters<typeof observing>[0] = { session: undefined };
  return {
    ...observing(shown),
    shown,
    open: () => (shown.session = { binding, open: true }),
  };
}
it("observes polling as a correlated read without publication, close or authority effects", async () => {
  const { host, request, open } = fixture();
  await expect(host.observePolling({})).rejects.toMatchObject({
    code: "connector_polling_unavailable",
  });
  expect(request).not.toHaveBeenCalled();
  open();
  request.mockImplementation(async (_method, _body, options = {}) => ({
    status: "ok",
    requestId: options.id!,
    context,
    data: {
      binding,
      state: "recent",
      observedAtMillis: "1700000000000",
      cycles: "10",
      ageSeconds: "1",
    },
  }));
  const observed = await host.observePolling({
    cycles: "10",
    lastSuccessMillis: "1699999999000",
  });
  expect(observed.state).toBe("recent");
  expect(Object.isFrozen(observed.binding)).toBe(true);
  expect(request).toHaveBeenCalledExactlyOnceWith(
    "computer.connector.polling",
    { binding, samples: { cycles: "10", lastSuccessMillis: "1699999999000" } },
    { id: expect.any(String), timeoutMs: 5000 },
  );
});
it("withholds original polling of a session that ended and refuses crossed result bindings", async () => {
  const { host, request, open, shown } = fixture();
  open();
  request.mockImplementationOnce(async (_method, _body, options = {}) => ({
    status: "ok",
    requestId: options.id!,
    context,
    data: {
      binding: { ...binding, runtimeId: "crossed" },
      state: "recent",
      observedAtMillis: "1700000000000",
    },
  }));
  await expect(host.observePolling({})).rejects.toMatchObject({
    code: "crossed_connector_polling",
  });
  const deferred = deferredOutcome();
  let originalId = "";
  request.mockImplementationOnce(async (_method, _body, options = {}) => {
    originalId = options.id!;
    return deferred.promise;
  });
  const pending = host.observePolling({});
  const rejected = expect(pending).rejects.toMatchObject({
    code: "connector_polling_unavailable",
  });
  shown.session = { binding, open: false };
  deferred.resolve({
    status: "ok",
    requestId: originalId,
    context,
    data: { binding, state: "recent", observedAtMillis: "1700000000000" },
  });
  await rejected;
  expect(request.mock.calls.map(([method]) => method)).toEqual([
    "computer.connector.polling",
    "computer.connector.polling",
  ]);
});

it.each([
  { state: "recent" },
  { state: "unknown", ageSeconds: "1" },
  { state: "recent", ageSeconds: "1", cycles: "crossed" },
])("refuses inconsistent polling result %j", async (data) => {
  const { host, request, open } = fixture();
  open();
  request.mockImplementationOnce(async (_method, _body, options = {}) => ({
    status: "ok",
    requestId: options.id!,
    context,
    data: { binding, observedAtMillis: "1700000000000", ...data },
  }));
  await expect(host.observePolling({})).rejects.toMatchObject({
    code: "invalid_connector_polling",
  });
});

it("observes health only through the original bound read, with a detached request and no effect", async () => {
  const { host, request, open } = fixture();
  await expect(host.observeHealth("instance-A")).rejects.toMatchObject({
    code: "connector_health_unavailable",
  });
  expect(request).not.toHaveBeenCalled();
  open();
  request.mockImplementation(async (_method, _body, options = {}) => ({
    status: "ok",
    requestId: options.id!,
    context,
    data: healthResult(),
  }));
  const source = healthSample();
  const pending = host.observeHealth("instance-A", source);
  source.snapshotAtMillis = "300000";
  const result = await pending;
  expect(result.sampleAtMillis).toBe("200000");
  expect(Object.isFrozen(result.binding)).toBe(true);
  expect(request).toHaveBeenCalledExactlyOnceWith(
    "computer.connector.health",
    { binding, expectedInstanceId: "instance-A", snapshot: healthSample() },
    { id: expect.any(String), timeoutMs: 5000 },
  );
});
it.each([
  { binding: { ...binding, runtimeId: "foreign" } },
  { expectedInstanceId: "foreign" },
  { sampleAtMillis: "200001" },
])("rejects crossed health echo %j without effects", async (changed) => {
  const { host, request, open } = fixture();
  open();
  request.mockImplementationOnce(async (_method, _body, options = {}) => ({
    status: "ok",
    requestId: options.id!,
    context,
    data: { ...healthResult(), ...changed },
  }));
  await expect(
    host.observeHealth("instance-A", healthSample()),
  ).rejects.toMatchObject({ code: "crossed_connector_health" });
  expect(request).toHaveBeenCalledTimes(1);
});
it("rejects malformed health state and retains original unknown outcomes", async () => {
  const { host, request, open } = fixture();
  open();
  request.mockImplementationOnce(async (_method, _body, options = {}) => ({
    status: "ok",
    requestId: options.id!,
    context,
    data: { ...healthResult(), reason: "raw-private-error" },
  }));
  await expect(
    host.observeHealth("instance-A", healthSample()),
  ).rejects.toMatchObject({ code: "invalid_connector_health" });
  request.mockImplementationOnce(async (_method, _body, options = {}) => ({
    status: "unknown",
    requestId: options.id!,
    context,
  }));
  await expect(
    host.observeHealth("instance-A", healthSample()),
  ).rejects.toMatchObject({ state: "unknown" });
  expect(request).toHaveBeenCalledTimes(2);
});
it("withholds a pending health result of a session that ended without replay", async () => {
  const { host, request, open, shown } = fixture();
  open();
  const deferred = deferredOutcome();
  let requestId = "";
  request.mockImplementationOnce(async (_method, _body, options = {}) => {
    requestId = options.id!;
    return deferred.promise;
  });
  const pending = host.observeHealth("instance-A", healthSample());
  const rejected = expect(pending).rejects.toMatchObject({
    code: "connector_health_unavailable",
  });
  shown.session = { binding, open: false };
  deferred.resolve({ status: "ok", requestId, context, data: healthResult() });
  await rejected;
  expect(request.mock.calls.map(([method]) => method)).toEqual([
    "computer.connector.health",
  ]);
});

it("reads health and polling over the session Go shows open", async () => {
  const shown = { session: { binding, open: true } };
  const { host, request } = observing(shown);
  expect(host.currentBinding).toBe(binding);
  await host.observeHealth("instance-A", healthSample());
  await host.observePolling({
    cycles: "10",
    lastSuccessMillis: "1699999999000",
  });
  expect(
    request.mock.calls.map(([method, body]) => [
      method,
      (body as { binding: unknown }).binding,
    ]),
  ).toEqual([
    ["computer.connector.health", binding],
    ["computer.connector.polling", binding],
  ]);
});
it.each([
  ["no session", undefined],
  ["a closed session", { binding, open: false }],
  ["another build", { binding: { ...binding, buildId: "other" }, open: true }],
])("refuses every read over %s before any request", async (_name, session) => {
  const { host, request } = observing({ session });
  expect(host.currentBinding).toBeUndefined();
  await expect(host.observeHealth("instance-A")).rejects.toMatchObject({
    code: "connector_health_unavailable",
  });
  await expect(host.observePolling({})).rejects.toMatchObject({
    code: "connector_polling_unavailable",
  });
  expect(request).not.toHaveBeenCalled();
});
it.each(["health", "polling"] as const)(
  "drops a %s answer of a session that ended while it was read",
  async (kind) => {
    const shown: { session: { binding: typeof binding; open: boolean } } = {
      session: { binding, open: true },
    };
    const { host, request } = observing(shown);
    const answer = request.getMockImplementation()!;
    request.mockImplementationOnce(async (...args) => {
      shown.session = { binding, open: false };
      return answer(...args);
    });
    const read =
      kind === "health"
        ? host.observeHealth("instance-A", healthSample())
        : host.observePolling({ cycles: "10" });
    await expect(read).rejects.toMatchObject({
      code: `connector_${kind}_unavailable`,
    });
  },
);

// Protocol doubles only. No real endpoint, native drain or installed acceptance.
const ownerBinding = {
  ...context,
  buildId: "build",
  runtimeId: "runtime",
  connectorGeneration: "1",
};
const stopped = (): ComputerConnectorHealthState => ({
  binding: ownerBinding,
  expectedInstanceId: "runtime",
  state: "stopped",
  reason: "owner_stopped",
  localReady: false,
  observedAtMillis: "200000",
  validUntilMillis: "245000",
});
const byOwner: ComputerConnectorSession = {
  binding: ownerBinding,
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
function ownerFixture(session: ComputerConnectorSession = byOwner) {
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
  const { host, request } = ownerFixture();
  const original = host.ownerStoppedBinding!;
  expect(original).toEqual(ownerBinding);
  const result = await host.observeOwnerStoppedHealth(original);
  expect(result).toEqual(stopped());
  expect(Object.isFrozen(result.binding)).toBe(true);
  expect(host.currentBinding).toBeUndefined();
  expect(request.mock.calls[0]![0]).toBe("computer.connector.health");
  expect(request.mock.calls[0]![1]).toEqual({
    binding: ownerBinding,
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
  ["an open session", { binding: ownerBinding, open: true }],
  ["a quit", { binding: ownerBinding, open: false, ended: "quit" }],
  ["an update", { binding: ownerBinding, open: false, ended: "update" }],
  ["a change", { binding: ownerBinding, open: false, ended: "change" }],
  ["a lost session", { binding: ownerBinding, open: false, ended: "lost" }],
  ["an end Go did not name", { binding: ownerBinding, open: false }],
  [
    "another build",
    {
      binding: { ...ownerBinding, buildId: "other" },
      open: false,
      ended: "owner",
    },
  ],
] as const)(
  "does not infer the owner's stop from %s",
  async (_name, session) => {
    const { host, shown, request } = ownerFixture();
    shown.session = session as ComputerConnectorSession | undefined;
    expect(host.ownerStoppedBinding).toBeUndefined();
    await expect(
      host.observeOwnerStoppedHealth(ownerBinding),
    ).rejects.toMatchObject({ code: "connector_health_unavailable" });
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
  ["binding", { binding: { ...ownerBinding, backendGeneration: "foreign" } }],
] as const)(
  "refuses contradictory or crossed retired health: %s",
  async (_name, change) => {
    const { host, request } = ownerFixture();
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
    const { host, request } = ownerFixture();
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
  [
    "a new session",
    { binding: { ...ownerBinding, runtimeId: "next" }, open: true },
  ],
  ["a lost core", undefined],
] as const)("a late stopped read cannot survive %s", async (_name, next) => {
  const { host, shown, request } = ownerFixture();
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
