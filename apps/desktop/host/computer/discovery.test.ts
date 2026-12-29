import { expect, it, vi } from "vitest";
import { discoverExecutables, type DiscoveryResult } from "./discovery";

const answer: DiscoveryResult = { candidates: [], searched: ["/a"] };

function core() {
  const discover = vi.fn(async () => answer);
  return { discover, link: { codexDiscovery: { discover } } };
}

it("asks the core for Codex", async () => {
  const { link, discover } = core();
  await expect(discoverExecutables("codex", link)).resolves.toBe(answer);
  expect(discover).toHaveBeenCalledTimes(1);
});

it("offers nothing without the core, and never a tunnel client", async () => {
  const { link, discover } = core();
  for (const asked of [
    discoverExecutables("codex", null),
    discoverExecutables("codex", undefined),
    discoverExecutables("tunnel-client", link),
  ])
    await expect(asked).rejects.toThrow("CODEX_HOST_DISCOVERY_FAILED");
  expect(discover).not.toHaveBeenCalled();
});
