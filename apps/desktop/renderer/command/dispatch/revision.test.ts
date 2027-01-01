import { expect, it } from "vitest";
import { ConfigurationRequestOrder } from "../../window/order";
import { configurationEvidenceRevision } from "./revision";

it("does not label an older model refresh with a newer task configuration", async () => {
  const order = new ConfigurationRequestOrder();
  const oldRequest = order.begin();
  let release!: () => void;
  const delayed = new Promise<void>((resolve) => {
    release = resolve;
  });
  let current = { status: "ready" as const, settings: { revision: 4 } };
  let displayed = { revision: 4, alias: "old" };
  const oldResponse = (async () => {
    await delayed;
    const revision = configurationEvidenceRevision(
      current,
      { status: "ready", settings: { revision: 4 } },
      order.isLatest(oldRequest),
    );
    if (revision !== null) displayed = { revision, alias: "old" };
  })();
  const newRequest = order.begin();
  current = { status: "ready", settings: { revision: 5 } };
  const revision = configurationEvidenceRevision(
    current,
    current,
    order.isLatest(newRequest),
  );
  if (revision !== null) displayed = { revision, alias: "new" };
  release();
  await oldResponse;
  expect(displayed).toEqual({ revision: 5, alias: "new" });
});
it("does not overwrite a newer model refresh even at the same settings revision", () => {
  const order = new ConfigurationRequestOrder();
  const old = order.begin();
  order.begin();
  const snapshot = { status: "ready" as const, settings: { revision: 5 } };
  expect(
    configurationEvidenceRevision(snapshot, snapshot, order.isLatest(old)),
  ).toBeNull();
  expect(
    configurationEvidenceRevision(snapshot, { status: "error" }, true),
  ).toBeNull();
});

it("checks publication order before labelling evidence for the same revision", () => {
  const current = {
    status: "ready" as const,
    settings: { revision: 7 },
    sequence: "9",
    engineGeneration: 2,
    assessment: { buildId: "a" },
  };
  expect(
    configurationEvidenceRevision(current, { ...current, sequence: "8" }, true),
  ).toBeNull();
  expect(
    configurationEvidenceRevision(
      current,
      { ...current, engineGeneration: 1, sequence: "15" },
      true,
    ),
  ).toBeNull();
  expect(configurationEvidenceRevision(current, current, true)).toBe(7);
});
