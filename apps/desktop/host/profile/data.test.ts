import { expect, it } from "vitest";
import { desktopIdentity } from "./channel";
import { desktopUserDataPath } from "./data";
it("rejects a Dev profile assertion for another directory", () => {
  const identity = desktopIdentity("dev", "/data");
  expect(() =>
    desktopUserDataPath(identity, {
      enabled: false,
      override: undefined,
      devProfileArguments: ["--farol-dev-user-data-dir=/other"],
    }),
  ).toThrow("DESKTOP_DEV_USER_DATA_MISMATCH");
});
