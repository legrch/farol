import { describe, expect, it, vi } from "vitest";

// The Settings service composition over a recording service constructor: how
// task-model answers are bound to the Go core they started on.

const captured = vi.hoisted(() => ({
  options: null as null | Record<string, (...args: never[]) => unknown>,
}));
vi.mock("../product", () => ({
  ProductConfigurationService: class {
    constructor(options: typeof captured.options) {
      captured.options = options;
    }
  },
}));

const { createConfigurationService } = await import("./service");

type Core = { resolveTaskModel: ReturnType<typeof vi.fn> };
function core(): Core {
  return { resolveTaskModel: vi.fn() };
}
function build(current: () => Core | null) {
  createConfigurationService({
    desktopGoCore: current as never,
    unanswered: () => [],
  });
  return { options: captured.options! };
}

describe("configuration service", () => {
  const policy = (options: typeof captured.options) =>
    options!.taskModelPolicy as (...a: unknown[]) => Promise<unknown>;

  it("answers task-model questions from the core it started on", async () => {
    const live = core();
    live.resolveTaskModel.mockResolvedValue("model");
    const { options } = build(() => live);
    await expect(policy(options)(1, [], null)).resolves.toBe("model");
  });

  it("refuses without a core and when the core changes mid-answer", async () => {
    await expect(
      policy(build(() => null).options)(1, [], null),
    ).rejects.toThrow("host_task_model_policy_unavailable");
    let current: Core | null = core();
    const next = core();
    current.resolveTaskModel.mockImplementation(async () => {
      current = next;
      return "stale";
    });
    await expect(
      policy(build(() => current).options)(1, [], null),
    ).rejects.toThrow("host_task_model_policy_changed");
  });
});
