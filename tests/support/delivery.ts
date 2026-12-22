import { createHash } from "node:crypto";
import { vi } from "vitest";
import { ChatCallerBridge } from "../../apps/desktop/bridge/caller.ts";
import type { Client } from "../../apps/desktop/bridge/client.ts";
import type {
  ChatCallerHandle,
  Json,
  Outcome,
} from "../../apps/desktop/bridge/wire.ts";

// Controlled HTTP writable and common-wire replies. No sockets/native/provider.
export const handle: ChatCallerHandle = {
  ticketId: "ticket",
  handleId: "handle",
  producerOperationId: "operation",
  callId: "call",
  relayBinding: "a".repeat(64),
  requestSHA256: "b".repeat(64),
};
export function delivery() {
  const data =
    'event: response.completed\ndata: {"type":"response.completed","sequence_number":9,"text":"🍐"}\n\n';
  return {
    issuanceId: "issue",
    handle: structuredClone(handle),
    firstSequence: "4",
    lastSequence: "9",
    data,
    dataBytes: String(Buffer.byteLength(data)),
    dataSHA256: createHash("sha256").update(data).digest("hex"),
  };
}
export function bridgeFixture(mutate: (out: Outcome) => Outcome = (o) => o) {
  const context = { profileId: "profile", backendGeneration: "backend" };
  const request = vi.fn<Client["request"]>(
    async (_method, _body, options = {}) =>
      mutate({
        status: "ok",
        requestId: options.id!,
        operationId: options.operationId!,
        context,
        data: delivery() as unknown as Json,
      }),
  );
  return {
    bridge: new ChatCallerBridge({
      request,
      verifiedContext: context,
    } as unknown as Client),
    request,
  };
}
