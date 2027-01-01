// The process of the engine a client talks to, for a test that ends it as a crash
// would or hears its diagnostics. The product has no use for it, so the client
// lends it to nobody; the compiler checks this one way in.
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import type { Client } from "../../apps/desktop/engine/bridge/client";

export function engineChild(client: Client): ChildProcessWithoutNullStreams {
  return client["pipe"]["child"];
}
