import { describe, expect, it } from "vitest";
import { exposeRelayDirectory } from "./witness";

describe("relay directory witness", () => {
  it("is absent outside the E2E run", () => {
    const app = {};
    exposeRelayDirectory(app, { FAROL_E2E: "0" }, () => "/private");
    expect("__farolE2ERelayDirectory" in app).toBe(false);
  });

  it("reads the directory at the moment it is asked", () => {
    const app = {} as { __farolE2ERelayDirectory?: unknown };
    let current: string | null = null;
    exposeRelayDirectory(app, { FAROL_E2E: "1" }, () => current);
    current = "/private/relay";
    expect(app.__farolE2ERelayDirectory).toBe("/private/relay");
    expect(Object.keys(app)).toEqual([]);
  });
});
