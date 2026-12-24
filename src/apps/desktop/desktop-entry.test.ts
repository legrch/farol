import { afterEach, describe, expect, it, vi } from "vitest";

const terminate = vi.fn();
const allowed = vi.fn(() => false);
vi.mock("electron", () => ({
  app: { exit: vi.fn() },
  dialog: { showErrorBox: vi.fn() },
}));
vi.mock("../../../apps/desktop/host/reason", () => ({
  startupNoticeAllowed: allowed,
  terminateDesktopStartup: terminate,
}));
// The composed host fails while it is evaluated.
vi.mock("./main", () => {
  throw new Error("COMPOSITION_FAILED");
});

afterEach(() => {
  vi.unstubAllEnvs();
  vi.resetModules();
  terminate.mockClear();
});

async function start(environment: string) {
  vi.stubEnv("FAROL_ENVIRONMENT", environment);
  await import("./desktop-entry");
  await vi.waitFor(() => expect(terminate).toHaveBeenCalledOnce());
  return terminate.mock.calls[0]!;
}

describe("desktop entry", () => {
  it("classifies a failed composition as a rejected startup", async () => {
    const [error, environment, ports] = await start("dev");
    expect(error).toBeInstanceOf(Error);
    expect(environment).toBe("dev");
    expect(ports).not.toHaveProperty("notify");
  });

  it("treats any other environment as Preview and offers the dialog only when allowed", async () => {
    allowed.mockReturnValueOnce(true);
    const [, environment, ports] = await start("production");
    expect(environment).toBe("preview");
    expect(ports).toHaveProperty("notify");
  });
});
