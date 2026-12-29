import path from "node:path";
import { expect, it } from "vitest";
import { desktopAppDataPath } from "./settings";

it("admits a persistent acceptance profile only for Dev", () => {
  const options = {
    enabled: false,
    override: undefined,
    acceptanceProfile: "1",
  };
  expect(desktopAppDataPath("dev", "/data", options)).toBe(
    path.join("/data", "Farol Dev Acceptance"),
  );
  expect(() => desktopAppDataPath("preview", "/data", options)).toThrow(
    "DESKTOP_ACCEPTANCE_PROFILE_CONFLICT",
  );
});

it("rejects a missing override even when the disposable root is named", () => {
  const root = "/tmp/farol-e2e-home-abcdef";
  expect(() =>
    desktopAppDataPath("dev", "/data", {
      enabled: true,
      override: undefined,
      testRoot: root,
      testHome: root,
      testProof: "12345678-1234-4321-8123-123456789abc",
    }),
  ).toThrow("DESKTOP_E2E_APP_DATA_INVALID");
});
