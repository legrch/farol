import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import { vi } from "vitest";
import { Client } from "../../apps/desktop/engine/bridge/client";
import { Decoder, frame } from "../../apps/desktop/engine/bridge/channel/frame";
import type { Context, Request } from "../../apps/desktop/engine/bridge/wire";

/**
 * The real client in front of a core that answers a call this late. No
 * process and no pipe of the system: `asked` is what the core was asked after
 * the handshake.
 */
export async function lateCore(
  peer: Context,
  after: number | ((method: string) => number),
  answer: (request: Request) => object,
) {
  const asked: Request[] = [];
  const child = Object.assign(new EventEmitter(), {
    pid: 123,
    exitCode: null,
    signalCode: null,
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    kill: vi.fn(() => true),
  });
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) =>
    decoder.push(bytes, (value) => {
      const request = value as Request;
      const { id, method, params } = request;
      const { operationId } = params;
      const hello = method === "core.handshake";
      if (!hello) asked.push(request);
      const data = hello
        ? {
            protocolMajor: 1,
            protocolMinor: 0,
            buildId: "build",
            ...peer,
            capabilities: [],
            maxFrameBytes: 1048576,
          }
        : answer(request);
      const result = { status: "ok", requestId: id, context: peer, data };
      const answered = { ...result, ...(operationId ? { operationId } : {}) };
      const say = () =>
        child.stdout.write(frame({ jsonrpc: "2.0", id, result: answered }));
      if (hello) say();
      else setTimeout(say, typeof after === "number" ? after : after(method));
    }),
  );
  const client = new Client(
    child as unknown as ChildProcessWithoutNullStreams,
    true,
  );
  const hello = { protocolMajor: 1, protocolMinor: 0, buildId: "build" };
  await client.handshake({ ...hello, profileId: peer.profileId }, 1000);
  return { client, asked, child };
}
