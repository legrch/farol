import { readFile } from "node:fs/promises";
import path from "node:path";
import { expect, it } from "vitest";
import { TUNNEL_CLIENT } from "./client";

it("keeps the bundled pin on the reviewed build of the dependency registry", async () => {
  const registry = JSON.parse(
    await readFile(
      path.resolve(
        import.meta.dirname,
        "../../../../../tooling/external-dependencies.json",
      ),
      "utf8",
    ),
  ) as {
    dependencies: {
      tunnelClient: {
        builds: Record<string, { sha256: string; bytes: number }>;
      };
    };
  };
  expect(registry.dependencies.tunnelClient.builds.arm64).toEqual({
    sha256: TUNNEL_CLIENT.sha256,
    bytes: TUNNEL_CLIENT.size,
  });
});
