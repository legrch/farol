import { expect, it } from "vitest";
import {
  operationsDirectory,
  operationsDirectoryFromLifecycleRoot,
} from "./paths.ts";

it("derives the Go process's operations directory from the lifecycle root", () => {
  expect(operationsDirectory("/profile")).toBe(
    "/profile/farol-state/operations",
  );
  expect(
    operationsDirectoryFromLifecycleRoot(
      "/profile/farol-private/secure-mcp-connector/computer-authority",
    ),
  ).toBe(operationsDirectory("/profile"));
});
