import { expect, it } from "vitest";
import { UpdateActionSchema, UpdateStateSchema } from "./state";

it("accepts only the two update requests", () => {
  for (const action of ["check", "restart"])
    expect(UpdateActionSchema.parse(action)).toBe(action);
  for (const action of ["quit", "install", { action: "check" }, null])
    expect(UpdateActionSchema.safeParse(action).success).toBe(false);
});

it("requires a launcher state and a three-part version only when ready", () => {
  expect(UpdateStateSchema.parse(null)).toBeNull();
  const ready = { state: "ready", version: "18446744073709551615.0.1" };
  expect(UpdateStateSchema.parse(ready)).toEqual(ready);
  for (const value of [
    { state: "unknown", version: "" },
    { state: "idle", version: "1.2.3" },
    { state: "ready", version: "" },
    { ...ready, extra: true },
    { ...ready, version: "18446744073709551616.0.1" },
    { ...ready, version: "1.02.3" },
    { ...ready, version: "1.2.3-test" },
  ])
    expect(UpdateStateSchema.safeParse(value).success).toBe(false);
});
