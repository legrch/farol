import { expect, it } from "vitest";
import { withSettingsEditLease } from "./lease";

it("releases the original operation only after the attempt settles", async () => {
  const events: string[] = [];
  const release = async (id: string) => {
    events.push(`release:${id}`);
  };
  await expect(
    withSettingsEditLease(
      "one",
      async () => {
        await Promise.resolve();
        events.push("attempt");
        return 7;
      },
      release,
    ),
  ).resolves.toBe(7);
  await expect(
    withSettingsEditLease(
      "two",
      () => Promise.reject(new Error("unknown result")),
      release,
    ),
  ).rejects.toThrow("unknown result");
  expect(events).toEqual(["attempt", "release:one", "release:two"]);
});
