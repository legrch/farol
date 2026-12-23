import { describe, expect, it, vi } from "vitest";
import { exportSupport } from "./evidence.ts";
import type { SupportExportRequest } from "./wire.ts";

const digest = "a".repeat(64);
const body: SupportExportRequest = {
  target: "/fixture/support.json",
  generatedAt: "2026-12-23T11:00:00.000Z",
  build: {
    schema: 1,
    product: "Farol",
    version: "0.2.7",
    bundleId: "io.github.legrch.farol",
    updateChannel: "local-preview-only",
    builtAt: "2026-12-20T09:00:00.000Z",
    sourceCommit: "b".repeat(40),
    sourceTreeDigest: digest,
    sourceDirty: false,
    buildId: digest,
  },
  runtimeState: "ready",
  nativeFilesystem: true,
  nativeAgent: false,
  liveProvider: false,
  node: "24.20.0",
  tasksTotal: 0,
  tasksRunning: 0,
  tasksWaiting: 0,
  tasksFailed: 0,
  writer: "1795514400000-00000000-0000-4000-8000-000000000001",
  unmappedCodes: 0,
  writeFailures: 0,
  droppedEntries: 0,
  unrecordedUncertainEntries: 0,
  rejectedMetadata: 0,
  recentRejections: [],
  activeLifecycles: [],
};
const receipt = { fileName: "support.json", bytes: 7, sha256: digest };
const context = {
  profileId: "a".repeat(64),
  backendGeneration: "generation",
};

type Sent = { id: string; operationId: string };

function client(answer: (sent: Sent) => object) {
  const request = vi.fn(
    async (_method: string, _body: unknown, options: unknown) =>
      answer(options as Sent) as never,
  );
  return { request, verifiedContext: context };
}

const ok = (sent: Sent, change: object = {}) => ({
  requestId: sent.id,
  operationId: sent.operationId,
  context,
  status: "ok",
  data: receipt,
  ...change,
});

describe("support report request", () => {
  it("asks once, as an effect, and answers the receipt", async () => {
    const core = client((sent) => ok(sent));
    await expect(exportSupport(core, body)).resolves.toEqual(receipt);
    expect(core.request).toHaveBeenCalledTimes(1);
    const [method, sent, options] = core.request.mock.calls[0]!;
    expect(method).toBe("computer.support.export");
    expect(sent).toBe(body);
    expect(options).toMatchObject({
      operationId: expect.any(String),
      timeoutMs: 30000,
    });
  });

  it.each([
    [
      "a refusal",
      { status: "refused", code: "SUPPORT_EXPORT_TOO_LARGE", data: undefined },
      "SUPPORT_EXPORT_TOO_LARGE",
    ],
    [
      "an unknown outcome",
      { status: "unknown", code: "SUPPORT_EXPORT_FAILED", data: undefined },
      "SUPPORT_EXPORT_FAILED",
    ],
    ["another request", { requestId: "other" }, "SUPPORT_EXPORT_FAILED"],
    ["another operation", { operationId: "other" }, "SUPPORT_EXPORT_FAILED"],
    [
      "another core",
      { context: { ...context, backendGeneration: "later" } },
      "SUPPORT_EXPORT_FAILED",
    ],
    [
      "a receipt with more than it",
      { data: { ...receipt, target: "/fixture" } },
      "SUPPORT_EXPORT_FAILED",
    ],
  ])("is no receipt after %s", async (_label, change, code) => {
    const core = client((sent) => {
      const outcome: Record<string, unknown> = ok(sent, change);
      if (outcome.data === undefined) delete outcome.data;
      return outcome;
    });
    await expect(exportSupport(core, body)).rejects.toThrow(code);
    expect(core.request).toHaveBeenCalledTimes(1);
  });

  it("does not send a lost request again", async () => {
    const core = client(() => {
      throw new Error("request_timeout");
    });
    await expect(exportSupport(core, body)).rejects.toThrow("request_timeout");
    expect(core.request).toHaveBeenCalledTimes(1);
  });

  it("sends nothing the wire does not carry", async () => {
    const core = client((sent) => ok(sent));
    await expect(
      exportSupport(core, { ...body, diagnostics: "x" } as never),
    ).rejects.toThrow("SUPPORT_EXPORT_FAILED");
    expect(core.request).not.toHaveBeenCalled();
  });
});
