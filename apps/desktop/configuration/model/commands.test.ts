import { describe, expect, it, vi } from "vitest";
import { guidedSettingsFixture } from "../../../../tests/fixtures/guided-onboarding";
import {
  ProductConfigurationResultSchema,
  ProductSettingsSchema,
} from "../../ipc/configuration/contract";
import {
  createConfigurationModel,
  type ConfigurationModelPorts,
  type ModelConfigurationCommand,
} from "./commands";

const snapshot = {
  status: "ready",
  settings: ProductSettingsSchema.parse(guidedSettingsFixture()),
} as const;

function scene(reply: unknown) {
  const rollback = vi.fn(async () => {
    if (reply instanceof Error) throw reply;
    return reply;
  });
  const ports = {
    configuration: () => ({ snapshot: () => snapshot }),
    configurationFailure: (error: string) =>
      ProductConfigurationResultSchema.parse({ ok: false, error, snapshot }),
    desktopGoCore: () => ({ model: { rollback } }),
  } as unknown as ConfigurationModelPorts;
  const model = createConfigurationModel(ports);
  return {
    rollback,
    run: () =>
      model.configureAdmittedModel({
        kind: "model.rollback",
      } as ModelConfigurationCommand),
  };
}

describe("model.rollback", () => {
  it.each([
    [true, false],
    [false, true],
    [false, false],
    [true, true],
  ])(
    "maps the block %s and selection %s",
    async (providerBlockRestored, providerSelectionRestored) => {
      const flags = { providerBlockRestored, providerSelectionRestored };
      const test = scene({ status: "done", ...flags });
      expect(await test.run()).toEqual({
        ok: true,
        snapshot,
        evidence: { kind: "model.config-rollback", ...flags },
      });
      expect(test.rollback).toHaveBeenCalledExactlyOnceWith();
    },
  );
  it.each([
    "MODEL_CONFIG_SYMLINK",
    "MODEL_CONFIG_MALFORMED",
    "MODEL_CONFIG_ROLLBACK_FAILED",
  ])("keeps %s", async (code) => {
    const test = scene({ status: "refused", code });
    expect(await test.run()).toEqual({ ok: false, snapshot, error: code });
    expect(test.rollback).toHaveBeenCalledOnce();
  });
  it.each([
    new Error("lost"),
    { status: "unknown", code: "MODEL_CONFIG_ROLLBACK_UNKNOWN" },
    { status: "done" },
  ])("never repeats a lost or uncertain write", async (reply) => {
    const test = scene(reply);
    expect(await test.run()).toEqual({
      ok: false,
      snapshot,
      error: "MODEL_CONFIG_ROLLBACK_UNKNOWN",
    });
    expect(test.rollback).toHaveBeenCalledOnce();
  });
});
