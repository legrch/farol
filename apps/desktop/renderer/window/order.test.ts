import { describe, expect, it } from "vitest";

import {
  ConfigurationRequestOrder,
  shouldAdoptConfigurationSnapshot,
} from "./order";

describe("configuration request order", () => {
  it("keeps an older completion from owning feedback after a newer request starts", () => {
    const order = new ConfigurationRequestOrder();
    const backgroundDiscovery = order.begin();
    const ownerAction = order.begin();

    expect(order.isLatest(backgroundDiscovery)).toBe(false);
    expect(order.isLatest(ownerAction)).toBe(true);
  });

  it("adopts only current-or-newer settings snapshots", () => {
    const current = {
      status: "ready" as const,
      settings: { revision: 4 },
    };

    expect(
      shouldAdoptConfigurationSnapshot(current, {
        status: "ready",
        settings: { revision: 3 },
      }),
    ).toBe(false);
    expect(
      shouldAdoptConfigurationSnapshot(current, {
        status: "ready",
        settings: { revision: 5 },
      }),
    ).toBe(true);
  });
});

it("orders publications independently of saved revision and starts over only for a newer engine", () => {
  const shown = {
    status: "ready" as const,
    settings: { revision: 7 },
    sequence: "9007199254740993",
    engineGeneration: 2,
    assessment: { buildId: "a" },
  };
  for (const previous of [
    { sequence: "9007199254740992" },
    { engineGeneration: 1, sequence: "9999999999999999" },
    { assessment: { buildId: "b" } },
    { settings: { revision: 6 }, sequence: "9007199254740994" },
  ]) {
    expect(
      shouldAdoptConfigurationSnapshot(shown, { ...shown, ...previous }),
    ).toBe(false);
  }
  expect(
    shouldAdoptConfigurationSnapshot(shown, {
      ...shown,
      engineGeneration: 3,
      sequence: "1",
    }),
  ).toBe(true);
  expect(shouldAdoptConfigurationSnapshot(shown, shown)).toBe(true);
});
