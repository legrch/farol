import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { vi } from "vitest";
import { Client } from "../../apps/desktop/engine/bridge/client.ts";
import {
  Decoder,
  frame,
} from "../../apps/desktop/engine/bridge/channel/frame.ts";
import type { Json, Request } from "../../apps/desktop/engine/bridge/wire.ts";

// A client over a framed in-memory peer that answers the handshake alone. It
// proves the client's rules, not what Go does.
function scripted() {
  const child = Object.assign(new EventEmitter(), {
    pid: 123,
    exitCode: null,
    signalCode: null,
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    kill: vi.fn(() => true),
  });
  const context = { profileId: "profile", backendGeneration: "backend" };
  const sent: Request[] = [];
  const reply = (
    request: Request,
    data: Json = {},
    refusal?: Readonly<{ status: "unavailable"; code: string }>,
  ) => {
    const { operationId } = request.params;
    child.stdout.write(
      frame({
        jsonrpc: "2.0",
        id: request.id,
        result: {
          ...(refusal ?? { status: "ok", data }),
          requestId: request.id,
          context,
          ...(operationId === undefined ? {} : { operationId }),
        },
      }),
    );
  };
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) =>
    decoder.push(bytes, (value) => {
      const request = value as Request;
      if (request.method !== "core.handshake") sent.push(request);
      else
        reply(request, {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "build",
          ...context,
          capabilities: [],
          maxFrameBytes: 1048576,
        });
    }),
  );
  const client = new Client(
    child as unknown as ChildProcessWithoutNullStreams,
    true,
  );
  const connect = () =>
    client.handshake(
      {
        protocolMajor: 1,
        protocolMinor: 0,
        buildId: "build",
        profileId: "profile",
      },
      1000,
    );
  const asked = (method: string) =>
    sent.filter((request) => request.method === method);
  return { child, client, connect, sent, reply, asked };
}
export async function connected() {
  const f = scripted();
  await f.connect();
  return f;
}
export const failure = (work: Promise<unknown>) =>
  work.then(
    () => undefined,
    (error: unknown) => error,
  );
