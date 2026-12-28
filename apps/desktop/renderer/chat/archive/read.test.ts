import { describe, expect, it, vi } from "vitest";
import { ZodError } from "zod";
import {
  storedPage,
  storedReply,
  storedSummary,
} from "../../../../../tests/fixtures/recovery-archive";
import { read } from "./read";

const context = { profileId: "profile", backendGeneration: "current" };
const summary = storedSummary();
const data = { kind: "archive-read", ...storedReply(summary) };
const answer = { context, result: { status: "ok", data } };

function fixture(reply: unknown = answer, superseded = false) {
  const open = vi.fn(() => ({ context, superseded: () => superseded }));
  const send = vi.fn(async () => structuredClone(reply));
  const ask = () => read({ open }, send, summary.key, summary.digest);
  return { open, send, ask };
}

describe("read of a stored reply", () => {
  it("asks once for the named copy and freezes the answer", async () => {
    const f = fixture();
    const copy = await f.ask();
    expect(f.send.mock.calls).toEqual([
      [
        {
          context,
          query: {
            kind: "archive-read",
            key: summary.key,
            digest: summary.digest,
          },
        },
      ],
    ]);
    expect(copy).toEqual(data);
    expect(Object.isFrozen(copy.summary)).toBe(true);
  });

  it("parses the request before it asks whether a read is available", async () => {
    const f = fixture();
    await expect(
      read({ open: f.open }, f.send, "not a key", summary.digest),
    ).rejects.toThrow(ZodError);
    expect(f.open).not.toHaveBeenCalled();
  });

  it("sends nothing while a read is not available", async () => {
    const send = vi.fn();
    await expect(
      read({ open: () => null }, send, summary.key, summary.digest),
    ).rejects.toThrow("RETIRED_REPLY_UNAVAILABLE");
    expect(send).not.toHaveBeenCalled();
  });

  it("calls a superseded answer stale before it parses it", async () => {
    await expect(fixture("not an answer", true).ask()).rejects.toThrow(
      "RETIRED_REPLY_STALE",
    );
  });

  it.each([
    ["another context", { ...answer, context: { ...context, profileId: "x" } }],
    ["another key", ok({ ...data, summary: storedSummary(2) })],
    [
      "another digest",
      ok({ ...data, summary: { ...summary, digest: "b".repeat(64) } }),
    ],
    ["another kind", ok({ kind: "archive-list", after: "", ...storedPage() })],
    ["a refused status", { context, result: { status: "refused" } }],
  ])("refuses %s as crossed", async (_name, reply) => {
    const f = fixture(reply);
    await expect(f.ask()).rejects.toThrow("RETIRED_REPLY_CROSSED");
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it("refuses a malformed answer", async () => {
    await expect(
      fixture(ok({ ...data, text: "x".repeat(8193) })).ask(),
    ).rejects.toThrow(ZodError);
  });
});

function ok(value: unknown) {
  return { context, result: { status: "ok", data: value } };
}
