import { describe, expect, it } from "vitest";
import { desktopIn, farolIn, requireDisposableMac } from "./mac.mjs";

const app = "/Applications/Farol.app/Contents";
const row = (pid, parent, command) => ({ pid, parent, command });
// The process table of a hosted Mac with 0.5.34, shortened.
const table = [
  row(1, 0, "/sbin/launchd"),
  row(1703, 1, `${app}/Resources/app/farol-backend run-desktop-launcher`),
  row(1712, 1703, "Farol"),
  row(1719, 1712, `${app}/Frameworks/Electron Helper --type=gpu-process`),
  row(1800, 1, "/usr/bin/other"),
];

describe("the hosted Mac of the real update", () => {
  it("knows the desktop by its launcher, whatever it calls itself", () => {
    expect(desktopIn(table)).toMatchObject({
      pid: 1712,
      launcher: table[1].command,
    });
    expect(desktopIn(table.filter(({ pid }) => pid !== 1712))).toBeUndefined();
    expect(farolIn(table).map(({ pid }) => pid)).toEqual([1703, 1712, 1719]);
  });

  it("starts on no machine but a disposable hosted one", () => {
    for (const env of [
      {},
      { GITHUB_ACTIONS: "true" },
      { GITHUB_ACTIONS: "true", RUNNER_ENVIRONMENT: "self-hosted" },
    ])
      expect(() => requireDisposableMac(env)).toThrow(
        "DISPOSABLE_HOSTED_MAC_REQUIRED",
      );
  });
});
