import { afterEach, expect, it, vi } from "vitest";
import { app, dialog } from "electron";
import { DESKTOP_STARTUP_FAILURE_PREFIX } from "./host/reason";

vi.mock("electron", () => ({
  app: { exit: vi.fn() },
  dialog: { showErrorBox: vi.fn() },
}));
vi.mock("./boot/run", () => {
  throw new Error("Invalid build configuration");
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

it("reports a boot import failure and exits without a dialog in noninteractive mode", async () => {
  vi.stubEnv("FAROL_NONINTERACTIVE", "1");
  const write = vi.spyOn(process.stderr, "write").mockReturnValue(true);
  await import("./main");
  await vi.dynamicImportSettled();
  expect(write).toHaveBeenCalledWith(
    expect.stringContaining(DESKTOP_STARTUP_FAILURE_PREFIX),
  );
  expect(dialog.showErrorBox).not.toHaveBeenCalled();
  expect(app.exit).toHaveBeenCalledExactlyOnceWith(1);
});
