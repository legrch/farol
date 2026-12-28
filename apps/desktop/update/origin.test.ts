import path from "node:path";
import { describe, expect, it } from "vitest";
import { resourcesOriginRefused } from "./origin";
import type { InstalledUpdateResourcesOrigin } from "./startup";

const userData = "/Users/someone/Library/Application Support/farol";
const operationId = "1".repeat(32);
const privateApp = path.join(
  userData,
  "installed-updates",
  operationId,
  "launch-Farol.app",
);
const origin = (over: object): InstalledUpdateResourcesOrigin =>
  ({
    kind: "shared-slot",
    slot: "/Applications/Farol.app",
    app: "/Applications/Farol.app",
    ...over,
  }) as never;

describe("resourcesOriginRefused", () => {
  const check = (
    value: InstalledUpdateResourcesOrigin,
    over: Partial<Parameters<typeof resourcesOriginRefused>[0]> = {},
  ) =>
    resourcesOriginRefused({
      origin: value,
      actualApp: value.app,
      userData,
      ...over,
    });
  it("accepts the shared slot and the operation's own private launch", () => {
    expect(check(origin({}))).toBe(false);
    expect(
      check(origin({ kind: "private-launch", operationId, app: privateApp })),
    ).toBe(false);
  });
  it("refuses another slot or another running app", () => {
    expect(check(origin({ slot: "/Other/Farol.app" }))).toBe(true);
    expect(check(origin({}), { actualApp: "/elsewhere" })).toBe(true);
  });
  it("refuses an unknown kind and a shared origin at another path", () => {
    expect(check(origin({ kind: "other" }))).toBe(true);
    expect(check(origin({ app: "/Other/Farol.app" }))).toBe(true);
  });
  it("refuses a private launch with a malformed id or another location", () => {
    expect(
      check(
        origin({ kind: "private-launch", operationId: "XYZ", app: privateApp }),
      ),
    ).toBe(true);
    expect(
      check(
        origin({
          kind: "private-launch",
          operationId,
          app: "/Applications/Farol.app",
        }),
      ),
    ).toBe(true);
  });
});
