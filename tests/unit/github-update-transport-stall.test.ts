import { createServer, type Server, type Socket } from "node:net";
import { afterEach, describe, expect, it } from "vitest";
import { openNativeHttps } from "../../src/modules/release/infra/native/github-update-transport";

// Discovery has no outer cap: it relies on this per-request total deadline.
describe("native HTTPS transport", () => {
  let server: Server | undefined;
  const sockets = new Set<Socket>();
  const timers = new Set<ReturnType<typeof setInterval>>();
  afterEach(async () => {
    for (const timer of timers) clearInterval(timer);
    timers.clear();
    for (const socket of sockets) socket.destroy();
    sockets.clear();
    await new Promise<void>((resolve) =>
      server ? server.close(() => resolve()) : resolve(),
    );
    server = undefined;
  });

  async function listen(onSocket: (socket: Socket) => void): Promise<number> {
    server = createServer((socket) => {
      sockets.add(socket);
      socket.on("error", () => undefined);
      onSocket(socket);
    });
    await new Promise<void>((resolve) =>
      server!.listen(0, "127.0.0.1", () => resolve()),
    );
    const address = server.address();
    if (typeof address !== "object" || address === null)
      throw new Error("no port");
    return address.port;
  }

  it("fails a request whose peer accepts the connection and never answers", async () => {
    const port = await listen(() => undefined);
    const started = Date.now();
    await expect(
      openNativeHttps(
        `https://127.0.0.1:${port}/`,
        {},
        300,
        new AbortController().signal,
      ),
    ).rejects.toThrow(/timeout/i);
    expect(Date.now() - started).toBeLessThan(5_000);
  });

  it("ends a peer that keeps the connection active with the total deadline, not the inactivity timeout", async () => {
    // A TLS record header that promises 16 KiB, then one byte every 50 ms: the
    // socket is never idle for the 400 ms inactivity window, yet the handshake
    // can never complete. Only the total deadline can end it.
    const port = await listen((socket) => {
      socket.write(Buffer.from([0x16, 0x03, 0x03, 0x40, 0x00]));
      const timer = setInterval(() => {
        if (!socket.destroyed) socket.write(Buffer.from([0x00]));
      }, 50);
      timers.add(timer);
    });
    const started = Date.now();
    await expect(
      openNativeHttps(
        `https://127.0.0.1:${port}/`,
        {},
        400,
        new AbortController().signal,
      ),
    ).rejects.toThrow("HTTPS total timeout");
    expect(Date.now() - started).toBeLessThan(5_000);
  });
});
