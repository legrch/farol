import path from "node:path";
import { expect, it } from "vitest";
import { desktopIdentity } from "../settings";
import { desktopCodexChildHomes, desktopCodexConfigPath } from "./child";

it("keeps the configured home separate from the installed config path", () => {
  const identity = desktopIdentity("preview", "/data");
  expect(
    desktopCodexChildHomes("preview", identity, "/home", "/custom"),
  ).toEqual({
    codexHomePath: "/custom",
    processHomePath: "/home",
  });
  expect(desktopCodexConfigPath("preview", identity, "/home")).toBe(
    path.join("/home", ".codex", "config.toml"),
  );
});

it.each(["dev", "owner-preview"] as const)(
  "keeps %s configuration and child homes private",
  (channel) => {
    const identity = desktopIdentity(channel, "/data");
    expect(
      desktopCodexChildHomes(channel, identity, "/home", "/custom"),
    ).toEqual({
      codexHomePath: identity.codexHome,
      processHomePath: path.join(
        identity.userData,
        "farol-private",
        "process-home",
      ),
    });
    expect(desktopCodexConfigPath(channel, identity, "/home")).toBe(
      path.join(identity.codexHome, "config.toml"),
    );
  },
);
