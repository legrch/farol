// The plain-Node half of the lock substitution vitest.config.ts makes: a child
// process a test starts loads the product outside Vite. Preload it with
// `node --import`, or import it before a dynamic import of the code under test.
// It does nothing except on Linux.
import { registerHooks } from "node:module";

const seam = new URL("../../apps/desktop/host/lock/open.ts", import.meta.url)
  .href;
const linux = new URL("../../apps/desktop/host/lock/linux.ts", import.meta.url)
  .href;

if (process.platform === "linux") {
  registerHooks({
    resolve(specifier, context, nextResolve) {
      const resolved = nextResolve(specifier, context);
      return resolved.url === seam ? { ...resolved, url: linux } : resolved;
    },
  });
}
