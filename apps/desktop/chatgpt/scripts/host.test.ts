import { expect, it } from "vitest";
import { cancelBindingPath } from "./host";

it("binds only the origin and document path", () => {
  expect(cancelBindingPath("https://chatgpt.com/c/abc///?x=1#anchor")).toBe(
    "https://chatgpt.com/c/abc",
  );
  expect(cancelBindingPath("/c/abc")).toBeNull();
});
