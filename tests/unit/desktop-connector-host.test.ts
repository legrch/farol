import { expect, it, vi } from "vitest";
import { ConnectorHostBridge } from "../../apps/desktop/bridge/computer/connector";
import type { Json, Outcome } from "../../apps/desktop/bridge/wire";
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

it("reads health, polling and verification over the session Go shows open", async () => {
  const shown = { session: { binding, open: true } };
  const { host, request } = observing(shown);
  expect(host.currentBinding).toBe(binding);
  await host.observeHealth("instance-A", healthSample());
  await host.observePolling({
    cycles: "10",
    lastSuccessMillis: "1699999999000",
  });
  await expect(host.verification()).resolves.toEqual({ binding });
  expect(
    request.mock.calls.map(([method, body]) => [
      method,
      (body as { binding: unknown }).binding,
    ]),
  ).toEqual([
    ["computer.connector.health", binding],
    ["computer.connector.polling", binding],
    ["computer.connector.verification", binding],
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
  await expect(host.verification()).rejects.toMatchObject({
    code: "connector_verification_unavailable",
  });
  expect(request).not.toHaveBeenCalled();
});
it.each(["health", "polling", "verification"] as const)(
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
        : kind === "polling"
          ? host.observePolling({ cycles: "10" })
          : host.verification();
    await expect(read).rejects.toMatchObject({
      code: `connector_${kind}_unavailable`,
    });
  },
);
