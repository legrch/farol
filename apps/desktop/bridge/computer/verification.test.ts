import { expect, it, vi } from "vitest";
import { ConnectorVerificationBridge } from "./verification";
import type { Json, Outcome } from "../wire";

const binding = {
  buildId: "build",
  profileId: "profile",
  backendGeneration: "backend",
  runtimeId: "runtime",
  connectorGeneration: "9007199254740993",
};
const context = { profileId: "profile", backendGeneration: "backend" };
function fixture() {
  const request = vi.fn(
    async (
      _method: string,
      _body: Json,
      options?: { id?: string },
    ): Promise<Outcome> => ({
      status: "ok",
      requestId: options!.id!,
      context,
      data: { binding },
    }),
  );
  return {
    request,
    bridge: new ConnectorVerificationBridge({ request }, binding),
  };
}
it("observes the session of its binding once", async () => {
  const f = fixture();
  expect(await f.bridge.observe()).toEqual({ binding });
  expect(f.request.mock.calls.map(([method, body]) => [method, body])).toEqual([
    ["computer.connector.verification", { binding }],
  ]);
});
it.each(["request", "context", "operation", "binding"])(
  "rejects a crossed %s without retry",
  async (mode) => {
    const f = fixture(),
      original = f.request.getMockImplementation()!;
    f.request.mockImplementation(async (...args) => {
      const response = structuredClone(await original(...args));
      return {
        ...response,
        ...(mode === "request" ? { requestId: "other" } : {}),
        ...(mode === "operation" ? { operationId: "unexpected" } : {}),
        ...(mode === "context"
          ? { context: { ...context, backendGeneration: "other" } }
          : {}),
        ...(mode === "binding"
          ? { data: { binding: { ...binding, runtimeId: "other" } } }
          : {}),
      };
    });
    await expect(f.bridge.observe()).rejects.toMatchObject({
      state: "unknown",
    });
    expect(f.request).toHaveBeenCalledTimes(1);
  },
);
it("preserves a backend refusal", async () => {
  const f = fixture();
  f.request.mockImplementation(async (_m, _b, options) => ({
    status: "unavailable",
    requestId: options!.id!,
    context,
    code: "owner_unavailable",
  }));
  await expect(f.bridge.observe()).rejects.toMatchObject({
    state: "unavailable",
    code: "owner_unavailable",
  });
  expect(f.request).toHaveBeenCalledTimes(1);
});
it("refuses a malformed binding", () => {
  expect(
    () => new ConnectorVerificationBridge({ request: vi.fn() }, {} as never),
  ).toThrow("invalid_connector_verification");
});
