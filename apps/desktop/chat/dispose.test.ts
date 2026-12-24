import { expect, it, vi } from "vitest";
import { disposeEach } from "./dispose";

it("disposes every page and throws the first failure after the last", () => {
  const pages = ["first", null, "third"].map((error) => ({
    dispose: vi.fn(() => {
      if (error) throw new Error(error);
    }),
  }));
  expect(() => disposeEach(pages)).toThrow("first");
  for (const page of pages) expect(page.dispose).toHaveBeenCalledOnce();
  expect(() => disposeEach([pages[1]!])).not.toThrow();
});
