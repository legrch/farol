import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { activationObligations, assertActivationDrained } from "./obligations";

let userData: string;
beforeEach(async () => {
  userData = await fs.mkdtemp(path.join(os.tmpdir(), "farol-obligations-"));
  await fs.mkdir(path.join(userData, "farol-state"), { mode: 0o700 });
});
afterEach(() => fs.rm(userData, { recursive: true, force: true }));

const state = (name: string) => path.join(userData, "farol-state", name);
const write = (name: string, value: unknown, mode = 0o600) =>
  fs.writeFile(state(name), JSON.stringify(value), { mode });
const quit = (change: object = {}) => ({
  schema: 1,
  at: "2026-10-01T00:00:00.000Z",
  drained: true,
  unconfirmed: [],
  ...change,
});

describe("activation obligations", () => {
  it("is drained only when nothing is owed", async () => {
    const report = await activationObligations(userData);
    expect(report).toMatchObject({
      obligations: [],
      unreadable: [],
      changed: [],
      drained: true,
    });
    expect(() => assertActivationDrained(report)).not.toThrow();
  });

  it("owes an unconfirmed quit", async () => {
    await write(
      "last-quit.json",
      quit({ drained: false, unconfirmed: ["core"] }),
    );
    const report = await activationObligations(userData);
    expect(report.obligations).toEqual(["QUIT_UNCONFIRMED:core"]);
    expect(report.drained).toBe(false);
    expect(() => assertActivationDrained(report)).toThrow(
      "PROMOTION_DRAIN_REQUIRED:QUIT_UNCONFIRMED:core",
    );
  });

  it.each([
    ["a newer schema", quit({ schema: 2 }), 0o600, "UNKNOWN_VERSION"],
    ["an extra field", quit({ extra: true }), 0o600, "MALFORMED"],
    ["a file others can read", quit(), 0o644, "UNSAFE"],
  ])("never reads %s as drained", async (_name, value, mode, reason) => {
    await write("last-quit.json", value, mode);
    const report = await activationObligations(userData);
    expect(report.unreadable).toEqual([`last-quit:${reason}`]);
    expect(report.drained).toBe(false);
    expect(() => assertActivationDrained(report)).toThrow(
      "PROMOTION_STATE_UNREADABLE",
    );
  });

  it("is not drained when state moves between the two reads", async () => {
    const report = await activationObligations(userData, {
      beforeConfirmation: () => write("last-quit.json", quit()),
    });
    expect(report.changed).toEqual(["last-quit"]);
    expect(report.drained).toBe(false);
    expect(() => assertActivationDrained(report)).toThrow(
      "PROMOTION_STATE_CHANGED:last-quit",
    );
  });

  it("refuses a relative user-data path", async () => {
    await expect(activationObligations("relative")).rejects.toThrow(
      "PROMOTION_USER_DATA_NOT_ABSOLUTE",
    );
  });
});
