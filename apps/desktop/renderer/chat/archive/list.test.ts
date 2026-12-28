import { describe, expect, it, vi } from "vitest";
import { ZodError } from "zod";
import {
  storedPage,
  storedReply,
} from "../../../../../tests/fixtures/recovery-archive";
import { list } from "./list";

const context = { profileId: "profile", backendGeneration: "current" };
const data = { kind: "archive-list", after: "", ...storedPage() };
const answer = { context, result: { status: "ok", data } };

function fixture(reply: unknown = answer, superseded = false) {
  const open = vi.fn(() => ({ context, superseded: () => superseded }));
  const send = vi.fn(async () => structuredClone(reply));
  return { session: { open }, open, send };
}

describe("list of stored replies", () => {
  it("asks once in the context of the read and freezes the answer", async () => {
    const f = fixture();
    const page = await list(f.session, f.send, "");
    expect(f.send.mock.calls).toEqual([
      [{ context, query: { kind: "archive-list", after: "" } }],
    ]);
    expect(page).toEqual(data);
    expect(Object.isFrozen(page.entries[0])).toBe(true);
  });

  it("parses the request before it asks whether a read is available", async () => {
    const f = fixture();
    await expect(list(f.session, f.send, "not a key")).rejects.toThrow(
      ZodError,
    );
    expect(f.open).not.toHaveBeenCalled();
  });

  it("sends nothing while a read is not available", async () => {
    const send = vi.fn();
    await expect(list({ open: () => null }, send, "")).rejects.toThrow(
      "RETIRED_REPLY_UNAVAILABLE",
    );
    expect(send).not.toHaveBeenCalled();
  });

  it("calls a superseded answer stale before it parses it", async () => {
    const f = fixture("not an answer", true);
    await expect(list(f.session, f.send, "")).rejects.toThrow(
      "RETIRED_REPLY_STALE",
    );
  });

  it.each([
    ["another context", { ...answer, context: { ...context, profileId: "x" } }],
    ["another cursor", ok({ ...data, after: "a".repeat(64) })],
    ["another kind", ok({ kind: "archive-read", ...storedReply() })],
    ["a refused status", { context, result: { status: "refused" } }],
    ["an unavailable status", { context, result: { status: "unavailable" } }],
    ["an unknown status", { context, result: { status: "unknown" } }],
  ])("refuses %s as crossed", async (_name, reply) => {
    const f = fixture(reply);
    await expect(list(f.session, f.send, "")).rejects.toThrow(
      "RETIRED_REPLY_CROSSED",
    );
    expect(f.send).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["a confirmed observation", ok({ ...data, observation: "confirmed" })],
    ["an effect", { context, result: { ...answer.result, ack: true } }],
    ["no answer", null],
  ])("refuses %s as malformed", async (_name, reply) => {
    const f = fixture(reply);
    await expect(list(f.session, f.send, "")).rejects.toThrow(ZodError);
  });
});

function ok(value: unknown) {
  return { context, result: { status: "ok", data: value } };
}
