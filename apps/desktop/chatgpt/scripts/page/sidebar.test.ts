import { expect, it, vi } from "vitest";
import { runInNewContext } from "node:vm";
import { collapseChatGptSidebarScript } from "./sidebar";

it("leaves a previously initialized document alone", () => {
  const previous = vi.fn();
  runInNewContext(collapseChatGptSidebarScript(), {
    __farolDefaultSidebarInitialized: true,
    __farolDefaultSidebarCollapse: previous,
  });
  expect(previous).not.toHaveBeenCalled();
});
