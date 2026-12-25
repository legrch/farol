import net from "node:net";

import { FarolModelRuntimeState } from "../../src/apps/desktop/farol-model-runtime-state";

/**
 * Records in the state root a port that only the calling test uses, and returns
 * it. A port that a listener on port 0 was given goes to any other process as
 * soon as it is closed, and the test files run beside each other. This one lies
 * below every range that the system hands out by itself (32768 up on Linux,
 * 49152 up on macOS), so once closed it stays closed.
 */
export async function recordOwnPort(stateRoot: string): Promise<number> {
  for (;;) {
    const port = 20_000 + Math.floor(Math.random() * 10_000);
    if (!(await free(port))) continue;
    await new FarolModelRuntimeState(stateRoot).persistPort(port);
    return port;
  }
}

function free(port: number): Promise<boolean> {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.once("error", (error: NodeJS.ErrnoException) =>
      error.code === "EADDRINUSE" ? resolve(false) : reject(error),
    );
    server.listen(port, "127.0.0.1", () => server.close(() => resolve(true)));
  });
}
