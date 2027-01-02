import { expect, it, vi } from "vitest";
import type { Pending } from "../call.ts";
import { ExpiredCalls } from "./expired.ts";
import type { Outcome, Response } from "../wire.ts";

const context = { profileId: "profile", backendGeneration: "backend" };
const answer = (id: string, given: Partial<Outcome> = {}): Response => ({
  jsonrpc: "2.0",
  id,
  result: { status: "ok", data: {}, requestId: id, context, ...given },
});
const pending = (given: Partial<Pending> = {}): Pending => ({
  callerId: "mine",
  method: "task.registry.read",
  kind: "read",
  resolve: vi.fn(),
  reject: vi.fn(),
  timer: setTimeout(() => {}, 0),
  ...given,
});

it("hands a late answer to its receiver under the caller's ID, once", () => {
  const expired = new ExpiredCalls();
  const late = vi.fn();
  const crossed = vi.fn();
  expired.keep("wire-1", pending({ late }));
  expect(expired.awaited("task.registry.read")).toBe(1);
  expect(expired.awaited("task.registry.edit")).toBe(0);
  expect(expired.take(answer("wire-1"), context, crossed)).toBe(true);
  expect(late).toHaveBeenCalledExactlyOnceWith(
    expect.objectContaining({ requestId: "mine", status: "ok" }),
  );
  expect(expired.awaited("task.registry.read")).toBe(0);
  expect(expired.take(answer("wire-1"), context, crossed)).toBe(false);
  expect(crossed).not.toHaveBeenCalled();
});

it("tells an answer that is not what the call asked for, and hands it to nobody", () => {
  const expired = new ExpiredCalls();
  const late = vi.fn();
  const crossed = vi.fn();
  expired.keep("wire-1", pending({ late, operationId: "effect" }));
  expect(expired.take(answer("wire-1"), context, crossed)).toBe(true);
  expect(crossed).toHaveBeenCalledExactlyOnceWith({
    lane: "expired-call",
    mismatch: "operation",
  });
  expect(late).not.toHaveBeenCalled();
});

it("keeps the place of a diagnostic until an answer fits it", () => {
  const expired = new ExpiredCalls();
  const crossed = vi.fn();
  const binding = {
    ...context,
    buildId: "build",
    runtimeId: "runtime",
    connectorGeneration: "1",
  };
  expired.keepDiagnostic("wire-1", {
    kind: "health",
    value: { deadlineMillis: 1, binding, expectedInstanceId: "instance" },
  });
  expect(expired.take(answer("wire-1"), context, crossed)).toBe(true);
  expect(crossed).toHaveBeenCalledExactlyOnceWith({
    lane: "expired-health",
    mismatch: "diagnostic",
  });
  expect(expired.diagnosticCount).toBe(1);
  const data = {
    binding,
    expectedInstanceId: "instance",
    state: "unobserved",
    reason: "missing_snapshot",
    localReady: false,
  };
  expect(expired.take(answer("wire-1", { data }), context, crossed)).toBe(true);
  expect(crossed).toHaveBeenCalledTimes(1);
  expect(expired.diagnosticCount).toBe(0);
});

it("forgets everything when the connection ended", () => {
  const expired = new ExpiredCalls();
  expired.keep("wire-1", pending());
  expired.clear();
  expect(expired.take(answer("wire-1"), context, vi.fn())).toBe(false);
});
