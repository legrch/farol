import { describe, expect, it, vi } from "vitest";
import { CodexDiscoveryBridge } from "./discovery";
import type { Client } from "../client";

const context = { profileId: "profile", backendGeneration: "generation" };
const candidate = {
  requestedPath: "/a",
  path: "/c",
  source: "homebrew",
  bytes: "7",
  sha256: "a".repeat(64),
  origin: "signed-by-openai",
  verdict: "offer",
};
const answer = { candidates: [candidate], searched: ["/a"] };

// The connection answers every request with its own identity, then `change`.
function bridge(change: Record<string, unknown> = {}) {
  const request = vi.fn(
    async (_method: string, _body: unknown, options: { id: string }) => ({
      requestId: options.id,
      context,
      status: "ok",
      data: answer,
      ...change,
    }),
  );
  const client = { request, verifiedContext: context };
  return {
    request,
    discovery: new CodexDiscoveryBridge(client as unknown as Client),
  };
}

describe("the Codex search over the core", () => {
  it("asks once, with no path, and only this call may expire", async () => {
    const { discovery, request } = bridge();
    await expect(discovery.discover()).resolves.toEqual({
      candidates: [{ ...candidate, bytes: 7 }],
      searched: ["/a"],
    });
    expect(request).toHaveBeenCalledExactlyOnceWith(
      "task.codex.discover",
      {},
      {
        id: expect.any(String),
        timeoutMs: 30_000,
        late: expect.any(Function),
      },
    );
  });

  it("says that a search was not finished", async () => {
    const { discovery } = bridge({ data: { ...answer, incomplete: true } });
    await expect(discovery.discover()).resolves.toMatchObject({
      incomplete: true,
    });
  });

  it.each([
    ["another request", { requestId: "other" }],
    ["another backend", { context: { ...context, backendGeneration: "x" } }],
    [
      "an open answer",
      {
        data: {
          ...answer,
          candidates: [{ ...candidate, verdict: "trusted" }],
        },
      },
    ],
    [
      "an inexact size",
      {
        data: {
          ...answer,
          candidates: [{ ...candidate, bytes: "90071992547409931" }],
        },
      },
    ],
    ["a refusal", { status: "refused", data: undefined }],
    [
      "an unfinished search",
      {
        status: "unavailable",
        code: "CODEX_HOST_DISCOVERY_FAILED",
        data: undefined,
      },
    ],
  ])("offers nothing from %s", async (_name, change) => {
    await expect(bridge(change).discovery.discover()).rejects.toThrow(
      "CODEX_HOST_DISCOVERY_FAILED",
    );
  });
});
