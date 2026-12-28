import { expect, it } from "vitest";
import { failure, success } from "./result";

it("does not offer a retry unless the failure says it is safe", () => {
  expect(failure("LOST")).toEqual({
    ok: false,
    error: { code: "LOST", retry: "never" },
  });
  expect(failure("BUSY", "safe").error.retry).toBe("safe");
  expect(success(1)).toEqual({ ok: true, value: 1 });
});
