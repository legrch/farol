import { describe, expect, it, vi } from "vitest";

// The Settings service composition over a recording service constructor: the
// store root, the Computer identity it recorded, and how task-model answers are
// bound to the Go core they started on.

const captured = vi.hoisted(() => ({
  root: "",
  options: null as null | Record<string, (...args: never[]) => unknown>,
}));
vi.mock("./product", () => ({
  ProductSettingsStore: class {
    constructor(options: { root: string }) {
      captured.root = options.root;
    }
  },
  ProductConfigurationService: class {
    constructor(_store: unknown, options: typeof captured.options) {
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
    root: "/state",
    desktopGoCore: current as never,
    unanswered: () => [],
  });
  return { options: captured.options! };
}

describe("configuration service", () => {
  it("stores Settings under the given root and reads its recorded identity", () => {
    const { options } = build(() => null);
    expect(captured.root).toBe("/state");
    // No profile marker under this root: a first run names its own Computer.
    expect((options.computerId as () => unknown)()).toBeNull();
  });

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
