// The product's Codex search for the real-host runs: Go searches, so this
// builds the core from this tree and asks it over the real frames. It runs no
// Codex.
import { execFileSync } from "node:child_process";
import { mkdtemp, realpath, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { spawnCore } from "../../apps/desktop/bridge/client";
import { CodexDiscoveryBridge } from "../../apps/desktop/bridge/discovery";

export async function discoverCodex(repository: string) {
  const root = await realpath(
    await mkdtemp(path.join(os.tmpdir(), "farol-search-")),
  );
  try {
    const binary = path.join(root, "farol");
    execFileSync("go", ["build", "-o", binary, "./apps/engine/cmd/farol"], {
      cwd: repository,
    });
    const client = await spawnCore(
      binary,
      "codex-search",
      "development",
      15_000,
    );
    try {
      return await new CodexDiscoveryBridge(client).discover();
    } finally {
      await client.close();
    }
  } finally {
    await rm(root, { recursive: true, force: true });
  }
}
