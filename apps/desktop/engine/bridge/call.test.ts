import { afterEach, describe, expect, it, vi } from "vitest";
import {
  behindSaveMillis,
  frameCall,
  kindOf,
  pendingCall,
  remainingMillis,
  type Call,
} from "./call.ts";
import { Decoder } from "./channel/frame.ts";

const call = (given: Partial<Call> = {}): Call => ({
  method: "task.registry.read",
  body: {},
  id: "mine",
  kind: "read",
  timeoutMs: 2000,
  ...given,
});
const settle = () => ({
  resolve: vi.fn(),
  reject: vi.fn(),
  timer: setTimeout(() => {}, 0),
});

afterEach(() => vi.useRealTimers());

it.each([
  ["task.registry.read", false, "read"],
  ["task.registry.read", true, "read"],
  ["task.registry.edit", false, "final"],
  ["task.registry.edit", true, "plain"],
  ["operation.log.append", false, "final"],
  ["chat.browser.next", false, "plain"],
  ["computer.connector.polling", false, "plain"],
  ["unknown.method", false, "final"],
] as const)(
  "decides what the loss of %s costs (late answer taken: %s): %s",
  (method, late, kind) => {
    expect(kindOf(method, late)).toBe(kind);
  },
);

describe("how long a call waits", () => {
  it.each([
    [{ kind: "read" }, behindSaveMillis],
    [{ kind: "read", late: () => {} }, 2000],
    [{ kind: "read", timeoutMs: 20_000 }, 20_000],
    [{ kind: "final" }, 2000 + behindSaveMillis],
    [{ kind: "final", timeoutMs: 20_000 }, 30_000],
    [{ kind: "plain" }, 2000],
    [{ kind: "question" }, 2000],
  ] as const)("is as its kind says for %j", (given, expected) => {
    expect(remainingMillis(call(given))).toBe(expected);
  });

  it("is never past a host deadline", () => {
    vi.useFakeTimers();
    const deadlineAtMillis = Date.now() + 700;
    expect(remainingMillis(call({ deadlineAtMillis }))).toBe(700);
    vi.setSystemTime(deadlineAtMillis + 1);
    expect(remainingMillis(call({ deadlineAtMillis }))).toBe(-1);
  });
});

describe("the frame of a call", () => {
  it("carries the wire ID, and nothing the host keeps for itself", () => {
    const context = { profileId: "profile", backendGeneration: "backend" };
    const framed = frameCall(
      call({ operationId: "effect", deadlineAtMillis: 1, late: () => {} }),
      "wire-1",
      context,
    );
    const read: unknown[] = [];
    new Decoder().push(framed as Buffer, (value) => read.push(value));
    expect(read).toEqual([
      {
        jsonrpc: "2.0",
        id: "wire-1",
        method: "task.registry.read",
        params: { body: {}, context, operationId: "effect" },
      },
    ]);
  });

  it("is refused when it is too long", () => {
    expect(
      frameCall(call({ body: "x".repeat(2 ** 20) }), "wire-1", undefined),
    ).toMatchObject({ state: "refused", code: "oversized_request" });
  });
});

it("copies what a diagnostic asked for", () => {
  const body = {
    binding: { runtimeId: "runtime" },
    samples: { cycles: "10", errors: "0" },
  };
  const pending = pendingCall(
    call({ method: "computer.connector.polling", kind: "plain", body }),
    undefined,
    5,
    settle(),
  );
  body.binding.runtimeId = "changed";
  body.samples.cycles = "99";
  expect(pending.observation).toEqual({
    deadlineMillis: 5,
    binding: { runtimeId: "runtime" },
    samples: { cycles: "10", errors: "0" },
  });
  expect(pending).not.toHaveProperty("poll");
});
