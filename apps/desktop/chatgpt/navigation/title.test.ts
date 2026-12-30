import { describe, expect, it } from "vitest";
import {
  CONVERSATION,
  contents,
  surface,
  type Surface,
} from "../../../../tests/fixtures/route";
import { routeTitle, applyRouteTitle, DEFAULT_ROUTE_TITLE } from "./title";

describe("window title", () => {
  it("falls back to the product title", () => {
    expect(DEFAULT_ROUTE_TITLE).toBe("ChatGPT · Farol");
    expect(routeTitle(undefined)).toBe("ChatGPT · Farol");
    expect(routeTitle("Sign in to ChatGPT")).toBe("Sign in to ChatGPT");
  });

  it("remembers the title and shows it on a live window", () => {
    const live = surface(contents(CONVERSATION));
    const remembered: string[] = [];
    applyRouteTitle("A title", {
      remember: (title) => remembered.push(title),
      surface: () => live,
    });
    expect(remembered).toEqual(["A title"]);
    expect(live.title).toBe("A title");
  });

  it("remembers the title without touching a missing or destroyed window", () => {
    const remembered: string[] = [];
    const ports = (current: Surface | null) => ({
      remember: (title: string) => remembered.push(title),
      surface: () => current,
    });
    applyRouteTitle("one", ports(null));
    const gone = surface(contents(CONVERSATION));
    gone.destroy();
    applyRouteTitle("two", ports(gone));
    expect(remembered).toEqual(["one", "two"]);
    expect(gone.title).toBeNull();
  });
});
