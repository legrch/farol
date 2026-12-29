import { expect, it } from "vitest";
import { runInNewContext } from "node:vm";
import { stampTurnScript, cancelBindScript } from "./cancel";

it("a late stamp cannot give an older turn the page", () => {
  const context = {
    window: {},
    location: { origin: "https://chatgpt.com", pathname: "/c/x" },
  };
  for (const epoch of [5, 4]) runInNewContext(stampTurnScript(epoch), context);
  expect(
    runInNewContext(
      cancelBindScript("https://chatgpt.com/c/x", "doc", 4),
      context,
    ),
  ).toEqual({ navigated: true });
});
