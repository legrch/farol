import { describe, expect, it, vi } from "vitest";
import { CodexProbeBridge, engineCodexCheck } from "./probe";
import type { Client } from "../client";

const context = { profileId: "profile", backendGeneration: "generation" };
const sha = "a".repeat(64);
const bound = {
  executablePath: "/real",
  executableSha256: sha,
  baseSchemaSha256: sha,
};
const lacking = {
  ...bound,
  status: "unavailable",
  code: "CODEX_HOST_HANDOFF_UNAVAILABLE",
};
const host = {
  executablePath: "/real",
  executableSha256: sha,
  version: "1.2.3",
  protocol: "codex-app-server/v2",
  schemaSha256: sha,
  capabilities: {
    dynamicTools: true,
    correlatedToolCalls: true,
    descendantObservation: true,
    collabObservation: true,
    compaction: true,
  },
  taskSource: { handoff: lacking, followup: lacking },
  taskControls: {},
  taskControlsRefused: { interrupt: "CODEX_HOST_SCHEMA_UNSAFE" },
};

// The connection answers every request with its own identity, then `change`.
function bridge(data: unknown, change: Record<string, unknown> = {}) {
  const request = vi.fn(
    async (_method: string, _body: unknown, options: { id: string }) => ({
      requestId: options.id,
      context,
      status: "ok",
      data,
      ...change,
    }),
  );
  const client = { request, verifiedContext: context };
  return {
    request,
    codex: new CodexProbeBridge(client as unknown as Client),
  };
}

const input = { executablePath: "/link" };

describe("the Codex check over the core", () => {
  it("asks once with the name and what a search read", async () => {
    const { codex, request } = bridge({ status: "completed", host });
    const expectedDiscovery = { canonicalPath: "/real", sha256: sha };
    await expect(codex.probe({ ...input, expectedDiscovery })).resolves.toEqual(
      {
        ...host,
        taskControlsRefused: {
          message: null,
          interrupt: "CODEX_HOST_SCHEMA_UNSAFE",
        },
      },
    );
    expect(request).toHaveBeenCalledExactlyOnceWith(
      "task.codex.probe",
      { executablePath: "/link", expected: expectedDiscovery },
      {
        id: expect.any(String),
        timeoutMs: 30_000,
        late: expect.any(Function),
      },
    );
  });

  it.each([
    "CODEX_HOST_SELECTION_INVALID",
    "CODEX_HOST_EXECUTABLE_UNSAFE",
    "CODEX_HOST_DISCOVERY_CANDIDATE_STALE",
    "CODEX_HOST_PROBE_FAILED",
  ])("fails with %s", async (code) => {
    const { codex } = bridge({ status: "refused", code });
    await expect(codex.probe(input)).rejects.toThrow(code);
  });

  it.each([
    ["1.2.3", "1.2.3"],
    [undefined, null],
  ])("says which check refused version %s", async (version, told) => {
    const { codex } = bridge({
      status: "refused",
      code: "CODEX_HOST_INCOMPATIBLE",
      check: "CODEX_HOST_SCHEMA_UNSAFE",
      ...(version ? { version } : {}),
    });
    await expect(codex.probe(input)).rejects.toMatchObject({
      message: "CODEX_HOST_INCOMPATIBLE",
      refused: { code: "CODEX_HOST_SCHEMA_UNSAFE", version: told },
    });
  });

  it.each<[string, unknown, Record<string, unknown>]>([
    ["another request", { status: "completed", host }, { requestId: "other" }],
    [
      "another backend",
      { status: "completed", host },
      { context: { ...context, backendGeneration: "x" } },
    ],
    ["an engine that found nothing out", undefined, { status: "unavailable" }],
    ["no host", { status: "completed" }, {}],
    ["no code", { status: "refused" }, {}],
    ["an open code", { status: "refused", code: "OTHER" }, {}],
    ["more than it says", { status: "completed", host, extra: 1 }, {}],
    [
      "a proof without its contract",
      {
        status: "completed",
        host: {
          ...host,
          taskSource: {
            handoff: { ...bound, status: "supported" },
            followup: lacking,
          },
        },
      },
      {},
    ],
  ])("takes %s for a failed check", async (_name, data, change) => {
    await expect(bridge(data, change).codex.probe(input)).rejects.toThrow(
      "CODEX_HOST_PROBE_FAILED",
    );
  });

  it("takes a lost answer for a failed check", async () => {
    const { codex, request } = bridge(undefined);
    request.mockRejectedValue(new Error("response_timeout"));
    await expect(codex.probe(input)).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
  });

  it("waits no more for a check that is given up", async () => {
    const { codex, request } = bridge(undefined);
    request.mockImplementation(() => new Promise<never>(() => undefined));
    const given = new AbortController();
    const check = codex.probe({ ...input, signal: given.signal });
    given.abort();
    await expect(check).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
    await expect(
      codex.probe({ ...input, signal: given.signal }),
    ).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
    expect(request).toHaveBeenCalledOnce();
  });

  it("fails without an engine", async () => {
    await expect(engineCodexCheck(() => null)(input)).rejects.toThrow(
      "CODEX_HOST_PROBE_FAILED",
    );
    const { codex } = bridge({ status: "completed", host });
    await expect(
      engineCodexCheck(() => ({ codexProbe: codex }))(input),
    ).resolves.toMatchObject({ version: "1.2.3" });
  });
});
