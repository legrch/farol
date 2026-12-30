import { describe, expect, it, vi } from "vitest";
import {
  CONVERSATION,
  HOME,
  contents,
  surface,
  type Surface,
  type Contents,
} from "../../../../tests/fixtures/route";
import { createConversationUrls, routeOwnsContents } from "./conversation";

function urlsHarness(
  input: {
    surface?: Surface | null;
    disposing?: boolean;
    loaded?: boolean;
    entryUrl?: string;
    listener?: boolean;
    e2eOrigin?: string | null;
  } = {},
) {
  const state = {
    surface: input.surface ?? null,
    disposing: input.disposing ?? false,
    loaded: input.loaded ?? true,
    entryUrl: input.entryUrl ?? HOME,
  };
  const changed = vi.fn();
  const urls = createConversationUrls<Contents>({
    surface: () => state.surface,
    disposing: () => state.disposing,
    loaded: () => state.loaded,
    entryUrl: () => state.entryUrl,
    setEntryUrl: (url) => {
      state.entryUrl = url;
    },
    e2eOrigin: () => input.e2eOrigin ?? null,
    homeUrl: HOME,
    changed: () => (input.listener === false ? undefined : changed),
  });
  return { state, changed, urls };
}

describe("route ownership", () => {
  it("owns only the live window's own contents while not closing", () => {
    const own = contents(CONVERSATION);
    const live = surface(own);
    expect(routeOwnsContents(false, live, own)).toBe(true);
    expect(routeOwnsContents(true, live, own)).toBe(false);
    expect(routeOwnsContents(false, null, own)).toBe(false);
    expect(routeOwnsContents(false, live, contents(CONVERSATION, 8))).toBe(
      false,
    );
    live.destroy();
    expect(routeOwnsContents(false, live, own)).toBe(false);
  });
});

describe("conversation address", () => {
  it("canonicalizes a conversation and remembers it for the owning window", () => {
    const own = contents(`${CONVERSATION}/`);
    const { state, urls } = urlsHarness({ surface: surface(own) });
    expect(urls.capture(own)).toBe(CONVERSATION);
    expect(state.entryUrl).toBe(CONVERSATION);
  });

  it("returns the address without remembering it for foreign contents", () => {
    const own = contents(CONVERSATION);
    const other = contents("https://chatgpt.com/c/zzzzzzzz9999", 9);
    const { state, urls } = urlsHarness({ surface: surface(own) });
    expect(urls.capture(other)).toBe("https://chatgpt.com/c/zzzzzzzz9999");
    expect(state.entryUrl).toBe(HOME);
  });

  it("does not remember an address while the route is closing", () => {
    const own = contents(CONVERSATION);
    const { state, urls } = urlsHarness({
      surface: surface(own),
      disposing: true,
    });
    expect(urls.capture(own)).toBe(CONVERSATION);
    expect(state.entryUrl).toBe(HOME);
  });

  it("reads null for destroyed contents and for a non-conversation page", () => {
    const own = contents(CONVERSATION);
    const { state, urls } = urlsHarness({ surface: surface(own) });
    own.destroyed = true;
    expect(urls.capture(own)).toBeNull();
    own.destroyed = false;
    own.url = HOME;
    expect(urls.capture(own)).toBeNull();
    expect(state.entryUrl).toBe(HOME);
  });

  it("accepts the fixture origin only when configured", () => {
    const own = contents("http://127.0.0.1:9/chatgpt/c/abcdef123456");
    const open = urlsHarness({
      surface: surface(own),
      e2eOrigin: "http://127.0.0.1:9",
    });
    expect(open.urls.capture(own)).toBe(
      "http://127.0.0.1:9/chatgpt/c/abcdef123456",
    );
    expect(urlsHarness({ surface: surface(own) }).urls.capture(own)).toBeNull();
  });

  it("reports the canonical conversation to the owner", () => {
    const own = contents(CONVERSATION);
    const { changed, urls } = urlsHarness({ surface: surface(own) });
    urls.report(own);
    expect(changed).toHaveBeenCalledExactlyOnceWith(CONVERSATION);
  });

  it("reports nothing without a listener, for foreign contents or while closing", () => {
    const own = contents(CONVERSATION);
    const noListener = urlsHarness({ surface: surface(own), listener: false });
    noListener.urls.report(own);
    expect(noListener.state.entryUrl).toBe(HOME);

    const foreign = urlsHarness({ surface: surface(own) });
    foreign.urls.report(contents(CONVERSATION, 9));
    expect(foreign.changed).not.toHaveBeenCalled();

    const closing = urlsHarness({ surface: surface(own), disposing: true });
    closing.urls.report(own);
    expect(closing.changed).not.toHaveBeenCalled();
    expect(closing.state.entryUrl).toBe(HOME);
  });

  it("clears the conversation when the window returns to the home page", () => {
    const own = contents(`${HOME}?x=1`);
    const { state, changed, urls } = urlsHarness({
      surface: surface(own),
      entryUrl: CONVERSATION,
    });
    urls.report(own);
    expect(state.entryUrl).toBe(HOME);
    expect(changed).toHaveBeenCalledExactlyOnceWith(null);
  });

  it("leaves the binding alone on another page, another origin or a bad URL", () => {
    const own = contents("https://chatgpt.com/gpts");
    const { state, changed, urls } = urlsHarness({
      surface: surface(own),
      entryUrl: CONVERSATION,
    });
    urls.report(own);
    own.url = "https://example.com/";
    urls.report(own);
    own.url = "not a url";
    urls.report(own);
    expect(state.entryUrl).toBe(CONVERSATION);
    expect(changed).not.toHaveBeenCalled();
  });

  it("reads the current address only from a live, loaded window", () => {
    const own = contents(CONVERSATION);
    const live = surface(own);
    const harness = urlsHarness({ surface: live });
    expect(harness.urls.current()).toBe(CONVERSATION);
    harness.state.loaded = false;
    expect(harness.urls.current()).toBeNull();
    harness.state.loaded = true;
    live.destroy();
    expect(harness.urls.current()).toBeNull();
    harness.state.surface = null;
    expect(harness.urls.current()).toBeNull();
  });

  it("retains the entry address only when it is a conversation", () => {
    expect(urlsHarness({ entryUrl: `${CONVERSATION}/` }).urls.retained()).toBe(
      CONVERSATION,
    );
    expect(urlsHarness({ entryUrl: HOME }).urls.retained()).toBeNull();
  });
});
