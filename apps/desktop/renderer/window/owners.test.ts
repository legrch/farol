import { expect, it, vi } from "vitest";
import type { PreloadApi } from "../../../../src/ui/renderer/contract";
import { createOwners } from "./owners";

it("makes every owner without asking the host anything", () => {
  const api = new Proxy({} as PreloadApi, {
    get(_target, name) {
      throw new Error(`asked for ${String(name)}`);
    },
  });
  const facade = {
    configure: vi.fn(),
    navigate: vi.fn(),
    refresh: vi.fn(),
    returnToSetup: vi.fn(),
  };
  const owners = createOwners({
    ...{ api, facade },
    keepAppearance: vi.fn(),
    keepShortcuts: vi.fn(),
    compact: () => false,
  });
  expect(owners.boot.booting()).toBe(true);
  expect(owners.store.snapshot().status).toBe("starting");
  for (const asked of Object.values(facade))
    expect(asked).not.toHaveBeenCalled();
});
