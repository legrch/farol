import { createHash } from "node:crypto";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { PassThrough } from "node:stream";
import { afterEach, describe, expect, it, vi } from "vitest";
import { CodexProxyWebSocket } from "./websocket";

// An in-memory proxy that answers the HTTP upgrade; no process or socket.
function connect(maxMessageBytes = 16) {
  const stdin = new PassThrough();
  const stdout = new PassThrough();
  const onMessage = vi.fn();
  const onFailure = vi.fn();
  let seen = "";
  stdin.on("data", (chunk: Buffer) => {
    seen += chunk.toString("latin1");
    const key = /Sec-WebSocket-Key: (.+)\r\n/iu.exec(seen)?.[1];
    if (!key || !seen.endsWith("\r\n\r\n")) return;
    seen = "";
    const accept = createHash("sha1")
      .update(`${key}258EAFA5-E914-47DA-95CA-C5AB0DC85B11`)
      .digest("base64");
    stdout.write(
      `HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`,
    );
  });
  const socket = new CodexProxyWebSocket(
    { stdin, stdout } as unknown as ChildProcessWithoutNullStreams,
    maxMessageBytes,
    1024,
    onMessage,
    onFailure,
  );
  clients.push(socket);
  const frame = (opcode: number, text: string) =>
    stdout.write(
      Buffer.concat([
        Buffer.from([0x80 | opcode, text.length]),
        Buffer.from(text),
      ]),
    );
  return { socket, stdout, onMessage, onFailure, frame };
}
const clients: CodexProxyWebSocket[] = [];
afterEach(() => {
  for (const client of clients.splice(0)) client.close();
});

describe("proxy WebSocket over pipes", () => {
  it("delivers text messages and completes a send", async () => {
    const f = connect();
    await f.socket.opened;
    await expect(f.socket.send("ping")).resolves.toBeUndefined();
    f.frame(1, "pong");
    await vi.waitFor(() =>
      expect(f.onMessage).toHaveBeenCalledWith(Buffer.from("pong")),
    );
    expect(f.onFailure).not.toHaveBeenCalled();
  });

  it("closes on a binary message", async () => {
    const f = connect();
    await f.socket.opened;
    f.frame(2, "raw");
    await vi.waitFor(() =>
      expect(f.onFailure).toHaveBeenCalledExactlyOnceWith("invalid_protocol"),
    );
    expect(f.onMessage).not.toHaveBeenCalled();
    await expect(f.socket.send("x")).rejects.toThrow("PIPE_FAILED");
  });

  it("refuses an oversized send and closes", async () => {
    const f = connect(4);
    await f.socket.opened;
    await expect(f.socket.send("12345")).rejects.toThrow("FRAME_TOO_LARGE");
    expect(f.onFailure).toHaveBeenCalledExactlyOnceWith("invalid_protocol");
  });

  it("classifies an early stdout end as a broken pipe after a grace", async () => {
    const f = connect();
    await f.socket.opened;
    f.stdout.end();
    await vi.waitFor(() =>
      expect(f.onFailure).toHaveBeenCalledExactlyOnceWith("pipe_failed"),
    );
  });

  it("fails opening when closed first, without reporting a failure", async () => {
    const f = connect();
    f.socket.close();
    await expect(f.socket.opened).rejects.toThrow("WEBSOCKET_UNAVAILABLE");
    expect(f.onFailure).not.toHaveBeenCalled();
  });
});
