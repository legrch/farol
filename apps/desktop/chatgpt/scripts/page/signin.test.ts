import { expect, it, vi } from "vitest";
import { runInNewContext } from "node:vm";
import { signInBannerScript, signInBannerRemovalScript } from "./signin";

it("does not duplicate a banner and removes the same element on exit", () => {
  const remove = vi.fn();
  const getElementById = vi.fn(() => ({ remove }));
  const context = { document: { getElementById } };
  runInNewContext(signInBannerScript("Return"), context);
  expect(remove).not.toHaveBeenCalled();
  runInNewContext(signInBannerRemovalScript(), context);
  expect(remove).toHaveBeenCalledOnce();
  expect(getElementById.mock.calls[0]).toEqual(getElementById.mock.calls[1]);
});
