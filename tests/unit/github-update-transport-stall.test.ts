import { createServer, type Server } from "node:net";
import { afterEach, describe, expect, it } from "vitest";
import { openNativeHttps } from "../../src/modules/release/infra/native/github-update-transport";

// Discovery has no outer cap: it relies on this per-request total deadline.
describe("native HTTPS transport", () => {
  let server: Server | undefined;
  afterEach(async () => {
    await new Promise<void>((resolve) =>
      server ? server.close(() => resolve()) : resolve(),
    );
    server = undefined;
  });

  it("fails a request whose peer accepts the connection and never answers", async () => {
    const sockets = new Set<import("node:net").Socket>();
    server = createServer((socket) => {
      sockets.add(socket);
      // Accept the TCP connection, then stay silent: the TLS handshake stalls.
    });
    await new Promise<void>((resolve) =>
      server!.listen(0, "127.0.0.1", () => resolve()),
    );
    const address = server.address();
    if (typeof address !== "object" || address === null)
      throw new Error("no port");
    const started = Date.now();
    try {
      await expect(
        openNativeHttps(
          `https://127.0.0.1:${address.port}/`,
          {},
          300,
          new AbortController().signal,
        ),
      ).rejects.toThrow(/timeout/i);
      expect(Date.now() - started).toBeLessThan(5_000);
    } finally {
      for (const socket of sockets) socket.destroy();
    }
  });
});
