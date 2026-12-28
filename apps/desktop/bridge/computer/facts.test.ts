import { describe, expect, it, vi } from "vitest";
import type { Client } from "../client.ts";
import { BridgeError, RequestNotSentError } from "../errors.ts";
import { DesktopFactsBridge } from "./facts.ts";
import type { Context, Json, Outcome } from "../wire.ts";

const peer: Context = { profileId: "profile", backendGeneration: "backend" };
const snapshot = {
  counter: "1",
  quit: false,
  update: false,
  agent: false,
  configuring: false,
  fresh: true,
};

/** One scripted answer for the one call a test makes. */
function bridge(answer: (id: string, operationId: string) => unknown) {
  const request = vi.fn(
    async (
      _method: string,
      _body: Json,
      options: { id: string; operationId?: string },
    ) => answer(options.id, options.operationId!) as Outcome,
  );
  return {
    request,
    facts: new DesktopFactsBridge({
      verifiedContext: peer,
      request: request as unknown as Client["request"],
    }),
  };
}
const answered = (data: Json) => (id: string, operationId: string) => ({
  status: "ok",
  requestId: id,
  operationId,
  context: peer,
  data,
});
const refused =
  (code: string, status = "refused") =>
  (id: string, operationId: string) => ({
    status,
    requestId: id,
    operationId,
    context: peer,
    code,
  });

describe("the desktop facts on the pipe", () => {
  it("pushes one snapshot as one effect of its own", async () => {
    const h = bridge(answered({ applied: true }));
    await expect(h.facts.push(snapshot)).resolves.toBe("applied");
    expect(h.request).toHaveBeenCalledTimes(1);
    const [method, body, options] = h.request.mock.calls[0]!;
    expect(method).toBe("computer.desktop.facts");
    expect(body).toEqual(snapshot);
    expect(options.operationId).toBeTruthy();
  });

  it("tells an older snapshot from an applied one", async () => {
    const h = bridge(answered({ applied: false }));
    await expect(h.facts.push(snapshot)).resolves.toBe("older");
  });

  it.each(["entered", "busy", "closed"] as const)(
    "gives Go's answer to an entry as it is: %s",
    async (admission) => {
      const h = bridge(answered({ admission }));
      await expect(h.facts.enter("chatgpt-task", "op-1")).resolves.toBe(
        admission,
      );
      expect(h.request.mock.calls[0]![1]).toEqual({
        kind: "chatgpt-task",
        operationId: "op-1",
      });
    },
  );

  it("tells what never left, what was refused and what is not known apart", async () => {
    const fail = (error: unknown) =>
      bridge(() => {
        throw error;
      }).facts.push(snapshot);
    await expect(fail(new RequestNotSentError())).resolves.toBe("unsent");
    await expect(
      bridge(refused("handler_backpressure", "unavailable")).facts.push(
        snapshot,
      ),
    ).resolves.toBe("unsent");
    await expect(
      bridge(refused("computer_desktop_invalid")).facts.push(snapshot),
    ).resolves.toBe("refused");
    await expect(
      fail(new BridgeError("unknown", "backend_exited")),
    ).resolves.toBe("unknown");
    // An answer of another shape proves nothing.
    await expect(
      bridge(answered({ applied: "yes" })).facts.push(snapshot),
    ).resolves.toBe("unknown");
  });
});
