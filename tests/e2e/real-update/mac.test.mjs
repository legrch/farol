import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { describe, expect, it } from "vitest";
import {
  applicationsLeft,
  archivesOnDisk,
  desktopIn,
  farolIn,
  requireDisposableMac,
} from "./mac.mjs";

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

  it("finds the archive of each search in its own download folder", () => {
    const folder = fs.mkdtempSync(path.join(os.tmpdir(), "real-update-"));
    try {
      expect(archivesOnDisk(path.join(folder, "absent"))).toEqual({});
      const write = (name, bytes) => {
        const file = path.join(folder, name);
        fs.mkdirSync(path.dirname(file), { recursive: true });
        fs.writeFileSync(file, Buffer.alloc(bytes));
      };
      write("download-a/github-updates/one.zip", 0);
      write("download-b/github-updates/two.zip", 7);
      write("operation/journal.json", 9);
      write("download-pending.json", 5);
      fs.mkdirSync(path.join(folder, "download-c"));
      expect(archivesOnDisk(folder)).toEqual({
        "download-a/github-updates/one.zip": 0,
        "download-b/github-updates/two.zip": 7,
      });
    } finally {
      fs.rmSync(folder, { recursive: true, force: true });
    }
  });

  it("finds every application that an update left", () => {
    const folder = fs.mkdtempSync(path.join(os.tmpdir(), "real-update-"));
    try {
      expect(applicationsLeft(path.join(folder, "absent"))).toEqual([]);
      const images = [
        "installed-execution/one/Farol.app",
        "operation-a/.spent-previous.app-1",
        "operation-b/staged.app",
      ];
      for (const name of [...images, "download-a/github-updates"])
        fs.mkdirSync(path.join(folder, name, "Contents/Inner.app"), {
          recursive: true,
        });
      fs.rmSync(path.join(folder, "download-a/github-updates/Contents"), {
        recursive: true,
      });
      fs.writeFileSync(path.join(folder, "operation-a/journal.json"), "{}");
      expect(applicationsLeft(folder)).toEqual(images);
    } finally {
      fs.rmSync(folder, { recursive: true, force: true });
    }
  });

  it("starts on no machine but a disposable hosted one", () => {
    const hosted = {
      GITHUB_ACTIONS: "true",
      RUNNER_ENVIRONMENT: "github-hosted",
    };
    for (const [env, platform] of [
      [{}, "darwin"],
      [{ GITHUB_ACTIONS: "true" }, "darwin"],
      [{ ...hosted, RUNNER_ENVIRONMENT: "self-hosted" }, "darwin"],
      [{ ...hosted, GITHUB_ACTIONS: undefined }, "darwin"],
      [hosted, "linux"],
    ])
      expect(() => requireDisposableMac(env, platform)).toThrow(
        "DISPOSABLE_HOSTED_MAC_REQUIRED",
      );
    expect(() => requireDisposableMac(hosted, "darwin")).not.toThrow();
  });
});
