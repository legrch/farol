import path from "node:path";
import { expect, it } from "vitest";
import { ownerPreviewIdentity } from "./preview";

it("derives both Preview roots from the fixed Preview directory", () => {
  const userData = path.join("/data", "Farol Preview");
  expect(ownerPreviewIdentity("/data")).toMatchObject({
    userData,
    sessionData: userData,
    codexHome: path.join(userData, "farol-private", "codex-home"),
  });
});
