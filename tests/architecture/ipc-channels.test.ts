// Every IPC channel has both ends: what the preload calls, main registers or
// sends, and nothing is registered or declared that the other side never uses.
import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { updatesChannels } from "../../apps/desktop/renderer/updates/contract";
import { channels } from "../../src/pkg/ipc/channels";

const root = path.resolve(import.meta.dirname, "../..");
const preload = "src/apps/desktop/preload.ts";
const sources = ["apps", "src"].flatMap((top) =>
  readdirSync(path.join(root, top), { recursive: true, encoding: "utf8" })
    .map((file) => `${top}/${file}`)
    .filter((file) => /\.tsx?$/u.test(file) && !/\.test\.tsx?$/u.test(file)),
);
const read = (file: string) => readFileSync(path.join(root, file), "utf8");
const main = sources
  .filter((file) => file !== preload && file !== "src/pkg/ipc/channels.ts")
  .map(read)
  .join("\n");
const bridge = read(preload);

const names = [
  ...Object.keys(channels).map((name) => `channels.${name}`),
  ...Object.keys(updatesChannels).map((name) => `updatesChannels.${name}`),
];
const calls = (text: string, method: string, name: string) =>
  new RegExp(`\\b${method}\\(\\s*${name.replace(".", "\\.")}\\b`, "u").test(
    text,
  );
const mentions = (text: string, name: string) =>
  new RegExp(`(?<![A-Za-z])${name.replace(".", "\\.")}\\b`, "u").test(text);

// Declared and listened to, but sent by nobody since ef4fea6a1. To be removed
// with the renderer's subscription; nothing may join it.
const unsent = ["channels.runtimeEvent"];

describe("IPC channels", () => {
  it("has a main side and a preload side for each", () => {
    expect(
      names.filter((name) => !mentions(bridge, name) || !mentions(main, name)),
    ).toEqual(unsent);
  });

  it("registers in main what the preload calls, and the reverse", () => {
    expect(
      names.filter(
        (name) =>
          calls(bridge, "ipcRenderer\\s*\\.invoke", name) !==
            calls(main, "ipcMain\\s*\\.handle", name) ||
          (calls(bridge, "ipcRenderer\\s*\\.send", name) &&
            !calls(main, "ipcMain\\s*\\.on", name)) ||
          (calls(main, "ipcMain\\s*\\.on", name) &&
            !calls(bridge, "ipcRenderer\\s*\\.send", name)),
      ),
    ).toEqual([]);
  });

  it("declares no channel twice", () => {
    const values = [
      ...Object.values(channels),
      ...Object.values(updatesChannels),
    ];
    expect(new Set(values).size).toBe(values.length);
  });
});
