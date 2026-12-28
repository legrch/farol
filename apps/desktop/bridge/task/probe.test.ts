import { describe, expect, it, vi } from "vitest";
import { CodexProbeBridge, engineCodexCheck } from "./probe";
import type { Client } from "../client";
import answers from "../../../../tests/fixtures/codex-probe-answers.json";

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
  taskControlsRefused: {},
};
const [handed, further] = ["b".repeat(64), "c".repeat(64)];
const witness = (kind: string) => ({
  kind: `codex-${kind}-schema/v1`,
  protocol: host.protocol,
  baseSchemaSha256: handed,
  schemaSha256: further,
});
const proven = {
  ...host,
  taskSource: {
    handoff: {
      ...bound,
      status: "supported",
      contract: {
        version: host.version,
        protocol: host.protocol,
        schemaSha256: handed,
        projectBoundCreateStatus: true,
      },
    },
    followup: { ...bound, status: "supported", contract: witness("followup") },
  },
  taskControls: { message: witness("message") },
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
    const { codex, request } = bridge({ status: "completed", host: proven });
    const expectedDiscovery = { canonicalPath: "/real", sha256: sha };
    await expect(codex.probe({ ...input, expectedDiscovery })).resolves.toEqual(
      {
        ...proven,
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

  // Go spells the same answers in apps/engine/modules/task/inbound/rpc/probe.
  it.each(Object.entries(answers))(
    "reads what the engine says of %s",
    async (_name, answer) => {
      const { taskControlsRefused, ...measured } = answer.host;
      await expect(bridge(answer).codex.probe(input)).resolves.toEqual({
        ...measured,
        taskControlsRefused: {
          message: null,
          interrupt: null,
          ...taskControlsRefused,
        },
      });
    },
  );

  it("tells a control that was found missing from one that was not read", async () => {
    const lacks = {
      ...proven,
      taskControls: { messageLacking: true, interrupt: witness("interrupt") },
      taskControlsRefused: { message: "CODEX_HOST_MESSAGE_UNAVAILABLE" },
    };
    await expect(
      bridge({ status: "completed", host: lacks }).codex.probe(input),
    ).resolves.toEqual({
      ...lacks,
      taskControlsRefused: {
        message: "CODEX_HOST_MESSAGE_UNAVAILABLE",
        interrupt: null,
      },
    });
    const { taskSource } = proven;
    const refused = proven.taskControlsRefused;
    for (const [name, change] of Object.entries({
      "lacking although it was not read": {
        taskControls: { messageLacking: true },
        taskControlsRefused: {
          ...refused,
          message: "CODEX_HOST_SCHEMA_UNSAFE",
        },
      },
      "lacking beside a proof": {
        taskControls: { ...proven.taskControls, messageLacking: true },
      },
      "missing and not said": {
        taskControls: {},
        taskControlsRefused: {
          ...refused,
          message: "CODEX_HOST_MESSAGE_UNAVAILABLE",
        },
      },
      "neither a proof nor a reason": { taskControlsRefused: {} },
      "a proof and a reason": {
        taskControlsRefused: {
          ...refused,
          message: "CODEX_HOST_SCHEMA_INVALID",
        },
      },
      "a reason of another control": {
        taskControlsRefused: { interrupt: "CODEX_HOST_MESSAGE_UNAVAILABLE" },
      },
      "a proof of another kind": {
        taskControls: { message: witness("interrupt") },
      },
      "a proof over another handoff": {
        taskControls: {
          message: { ...witness("message"), baseSchemaSha256: sha },
        },
      },
      "a control without the handoff": {
        taskSource: { handoff: lacking, followup: lacking },
      },
      "a follow-up without the handoff": {
        taskSource: { ...taskSource, handoff: lacking },
        taskControls: {},
        taskControlsRefused: {},
      },
      "a source of another file": {
        taskSource: {
          ...taskSource,
          handoff: { ...taskSource.handoff, executablePath: "/other" },
        },
      },
      "a handoff of another version": { version: "1.2.4" },
      "an open reason": {
        taskSource: {
          ...taskSource,
          followup: { ...lacking, code: "CODEX_HOST_OTHER" },
        },
      },
      "a capability that is lacking": {
        capabilities: { ...host.capabilities, compaction: false },
      },
      "another protocol": { protocol: "codex-app-server/v3" },
      "a digest that is none": { schemaSha256: "" },
    }))
      await expect(
        bridge({
          status: "completed",
          host: { ...proven, ...change },
        }).codex.probe(input),
        name,
      ).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
  });

  it("takes another file than the one that a search read for a failed check", async () => {
    const { codex } = bridge({ status: "completed", host });
    for (const expectedDiscovery of [
      { canonicalPath: "/other", sha256: sha },
      { canonicalPath: "/real", sha256: handed },
    ])
      await expect(
        codex.probe({ ...input, expectedDiscovery }),
      ).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
  });

  it.each([1, 2])(
    "takes a connection that ended at look %i for a failed check",
    async (at) => {
      let looks = 0;
      const client = {
        request: async (_method: string, _body: unknown, { id = "" }) => ({
          requestId: id,
          context,
          status: "ok",
          data: { status: "completed", host },
        }),
        get verifiedContext() {
          if (++looks === at) throw new Error("backend_unavailable");
          return context;
        },
      };
      await expect(
        new CodexProbeBridge(client as unknown as Client).probe(input),
      ).rejects.toThrow("CODEX_HOST_PROBE_FAILED");
      expect(looks).toBe(at);
    },
  );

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
