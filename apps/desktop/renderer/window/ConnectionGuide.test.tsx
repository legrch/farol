import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { ConnectionGuide } from "./ConnectionGuide";

it("tells the four steps in order and offers no control", () => {
  const page = document.createElement("div");
  page.innerHTML = renderToStaticMarkup(<ConnectionGuide />);
  expect(
    [...page.querySelectorAll("li strong")].map((step) => step.textContent),
  ).toEqual([
    "Sign in.",
    "Workspaces.",
    "Connect this Mac.",
    "Add to ChatGPT.",
  ]);
  expect(page.querySelectorAll("button, input, a")).toHaveLength(0);
});
