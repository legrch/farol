import { describe, expect, it, vi } from "vitest";
import { guidedSettingsFixture } from "../../../tests/fixtures/guided-onboarding";
import {
  ProductConfigurationResultSchema,
  ProductSettingsSchema,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import {
  createConfigurationModel,
  type ConfigurationModelPorts,
  type ModelConfigurationCommand,
} from "./model";

// These scripted ports cover command routing, refusal order and call order
// only. They do not qualify a native filesystem or a production profile.
const configPath = "/fixture/codex-home/config.toml";
const snapshot = {
  status: "ready",
  settings: ProductSettingsSchema.parse(guidedSettingsFixture()),
} as const;

function command(value: object): ModelConfigurationCommand {
  return value as ModelConfigurationCommand;
}

function failureOf(result: ProductConfigurationResult) {
  return result.ok ? null : result.error;
}

type Step = "rollbackBlock" | "rollbackSelection";

function scene(overrides: Partial<ConfigurationModelPorts> = {}) {
  const events: string[] = [];
  const failure = (error: string): ProductConfigurationResult =>
    ProductConfigurationResultSchema.parse({ ok: false, error, snapshot });
  // Each step records itself, then returns its scripted value or throws it.
  const script: Record<Step, unknown> = {
    rollbackBlock: { status: "restored" },
    rollbackSelection: { status: "restored" },
  };
  const step = async (name: Step) => {
    events.push(name);
    const value = script[name];
    if (value instanceof Error) throw value;
    return value as never;
  };
  const configuration = {
    snapshot: vi.fn(() => {
      events.push("snapshot");
      return snapshot;
    }),
  };
  const ports = {
    configuration: () => configuration,
    configurationFailure: vi.fn((code: string) => {
      events.push(`failure:${code}`);
      return failure(code);
    }),
    farolModelCodexConfigPath: vi.fn(() => {
      events.push("configPath");
      return configPath;
    }),
    rollbackFarolModelConfigBlock: vi.fn((..._arguments: unknown[]) =>
      step("rollbackBlock"),
    ),
    rollbackFarolModelProviderSelection: vi.fn((..._arguments: unknown[]) =>
      step("rollbackSelection"),
    ),
    ...overrides,
  };
  const handler = createConfigurationModel(
    ports as unknown as ConfigurationModelPorts,
  );
  return {
    events,
    ports,
    configuration,
    handler,
    set: (name: Step, value: unknown) => {
      script[name] = value;
    },
  };
}

function evidenceOf(result: ProductConfigurationResult) {
  if (!result.ok) throw new Error(`expected success, got ${result.error}`);
  return (result as { evidence?: unknown }).evidence;
}

describe("model.rollback", () => {
  it("rolls the selection back before the block and reports both", async () => {
    const s = scene();
    s.set("rollbackBlock", {
      status: "not_present",
    } as never);
    const result = await s.handler.configureAdmittedModel(
      command({ kind: "model.rollback" }),
    );
    expect(evidenceOf(result)).toEqual({
      kind: "model.config-rollback",
      providerBlockRestored: false,
      providerSelectionRestored: true,
    });
    expect(s.events).toEqual([
      "configPath",
      "rollbackSelection",
      "rollbackBlock",
      "snapshot",
    ]);
    expect(s.ports.rollbackFarolModelProviderSelection).toHaveBeenCalledWith(
      configPath,
    );
    expect(s.ports.rollbackFarolModelConfigBlock).toHaveBeenCalledWith(
      configPath,
    );
  });

  it("reports a restored block with an absent selection", async () => {
    const s = scene();
    s.set("rollbackSelection", {
      status: "not_present",
    } as never);
    const result = await s.handler.configureAdmittedModel(
      command({ kind: "model.rollback" }),
    );
    expect(evidenceOf(result)).toEqual({
      kind: "model.config-rollback",
      providerBlockRestored: true,
      providerSelectionRestored: false,
    });
  });

  it.each([
    ["symlink", "MODEL_CONFIG_SYMLINK"],
    ["malformed", "MODEL_CONFIG_MALFORMED"],
  ] as const)(
    "stops at a %s selection without touching the block",
    async (status, code) => {
      const s = scene();
      s.set("rollbackSelection", {
        status,
      } as never);
      const result = await s.handler.configureAdmittedModel(
        command({ kind: "model.rollback" }),
      );
      expect(failureOf(result)).toBe(code);
      expect(s.events).toEqual([
        "configPath",
        "rollbackSelection",
        `failure:${code}`,
      ]);
      expect(s.ports.rollbackFarolModelConfigBlock).not.toHaveBeenCalled();
    },
  );

  it.each([
    ["symlink", "MODEL_CONFIG_SYMLINK"],
    ["malformed", "MODEL_CONFIG_MALFORMED"],
  ] as const)(
    "refuses a %s block after the selection rolled back",
    async (status, code) => {
      const s = scene();
      s.set("rollbackBlock", {
        status,
      } as never);
      const result = await s.handler.configureAdmittedModel(
        command({ kind: "model.rollback" }),
      );
      expect(failureOf(result)).toBe(code);
      expect(s.events).toEqual([
        "configPath",
        "rollbackSelection",
        "rollbackBlock",
        `failure:${code}`,
      ]);
    },
  );

  it.each([
    ["selection", "rollbackSelection", 0],
    ["block", "rollbackBlock", 1],
  ] as const)(
    "turns a thrown %s rollback into one failure without a retry",
    async (_label, port, blockCalls) => {
      const s = scene();
      s.set(port, new Error("FIXTURE"));
      const result = await s.handler.configureAdmittedModel(
        command({ kind: "model.rollback" }),
      );
      expect(failureOf(result)).toBe("MODEL_CONFIG_ROLLBACK_FAILED");
      expect(s.ports.rollbackFarolModelProviderSelection).toHaveBeenCalledTimes(
        1,
      );
      expect(s.ports.rollbackFarolModelConfigBlock).toHaveBeenCalledTimes(
        blockCalls,
      );
    },
  );
});
