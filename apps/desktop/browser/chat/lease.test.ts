import { expect, it } from "vitest";
import { BrowserLeases } from "./lease";

it("accepts at most fifteen seconds of remaining lease time", () => {
  const leases = new BrowserLeases({
    lookup: () => undefined,
    translations: [],
    nowMillis: () => 100,
  });
  expect(leases.deadline("15100")).toBe(15100);
  for (const value of ["100", "15101", "NaN"])
    expect(() => leases.deadline(value)).toThrow("chat_browser_deadline");
});
