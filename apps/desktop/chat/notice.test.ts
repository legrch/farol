import { describe, expect, it, vi } from "vitest";
import { PageNoticeSchema } from "../../../src/pkg/ipc/runtime";
import { createPageNotice } from "./notice";

function subject() {
  let time = 0;
  const notice = createPageNotice(() => time);
  const effects = {
    openExternal: vi.fn(),
    again: vi.fn(() => true),
    told: vi.fn(),
  };
  const published: unknown[] = [];
  notice.follow((next) => published.push(next));
  const now = (action: string, id?: number) =>
    notice.answer({ action, ...(id === undefined ? {} : { id }) }, effects);
  // The owner answers once he has had time to read.
  const answer = (action: string, id?: number) => {
    time += 1_000;
    return now(action, id);
  };
  const wait = (ms: number) => (time += ms);
  return { notice, effects, published, answer, now, wait };
}

describe("a link the owner clicked that Farol does not open", () => {
  it("is offered to the browser once, and opened only when asked", () => {
    const h = subject();
    h.notice.refused("https://example.com/a?q=secret", true);
    const shown = h.notice.current()!;
    expect(shown).toEqual({
      id: shown.id,
      kind: "link-refused",
      origin: "https://example.com",
    });
    expect(JSON.stringify(h.published)).not.toContain("secret");
    expect(h.effects.openExternal).not.toHaveBeenCalled();
    h.answer("open", shown.id + 1);
    expect(h.effects.openExternal).not.toHaveBeenCalled();
    h.answer("open", shown.id);
    h.answer("open", shown.id);
    expect(h.effects.openExternal).toHaveBeenCalledExactlyOnceWith(
      "https://example.com/a?q=secret",
    );
    expect(h.notice.current()).toBeNull();
  });

  it("cannot be answered as it appears", () => {
    const h = subject();
    h.notice.refused("https://example.com/", true);
    const { id } = h.notice.current()!;
    h.wait(500);
    h.now("open", id);
    expect(h.effects.openExternal).not.toHaveBeenCalled();
    h.wait(500);
    h.now("open", id);
    expect(h.effects.openExternal).toHaveBeenCalledOnce();
  });

  it.each([
    "http://example.com/",
    "https://user:pw@example.com/",
    "https://user@example.com/",
    "https://127.0.0.1/",
    "https://[::1]/",
    "https://localhost/",
    "https://printer.local/",
    "file:///etc/hosts",
    "javascript:alert(1)",
    "mailto:someone@example.com",
    "not an address",
    `https://${"a".repeat(60)}.${"b".repeat(60)}.${"c".repeat(60)}.${"d".repeat(60)}.${"e".repeat(60)}.com/`,
    `https://example.com/${"a".repeat(4_096)}`,
  ])("is only named when it is %s", (url) => {
    const h = subject();
    h.notice.refused(url, true);
    const shown = h.notice.current()!;
    expect(shown).toEqual({ id: shown.id, kind: "link-refused" });
    expect(PageNoticeSchema.safeParse(shown).success).toBe(true);
    h.answer("open", shown.id);
    expect(h.effects.openExternal).not.toHaveBeenCalled();
  });

  it("is never offered when the page asked for it by itself", () => {
    const h = subject();
    h.notice.refused("https://example.com/", false);
    const shown = h.notice.current()!;
    expect(shown).toEqual({ id: shown.id, kind: "address-refused" });
    h.answer("open", shown.id);
    expect(h.effects.openExternal).not.toHaveBeenCalled();
  });

  it("is not replaced by what the page asks for by itself", () => {
    const h = subject();
    h.notice.refused("https://example.com/", true);
    h.notice.refused("https://ads.example.net/", false);
    expect(h.notice.current()).toMatchObject({
      origin: "https://example.com",
    });
  });
});

describe("what the page asks for by itself", () => {
  it("is said once in a document, so it cannot move the page again", () => {
    const h = subject();
    h.notice.refused("https://ads.example.net/", false);
    h.answer("dismiss", h.notice.current()!.id);
    h.notice.refused("https://ads.example.net/", false);
    h.notice.refused("https://other.example.net/", false);
    expect(h.published).toHaveLength(2);
    h.notice.left();
    h.notice.refused("https://ads.example.net/", false);
    expect(h.notice.current()).toMatchObject({ kind: "address-refused" });
  });

  it("is published once however often it is asked", () => {
    const h = subject();
    h.notice.refused("https://ads.example.net/", false);
    h.notice.refused("https://ads.example.net/", false);
    h.notice.signInFailed();
    h.notice.signInFailed();
    expect(h.published).toHaveLength(2);
  });

  it("leaves with the document it was said about", () => {
    const h = subject();
    h.notice.refused("https://example.com/", true);
    h.notice.left();
    expect(h.notice.current()).toBeNull();
    h.notice.left();
    expect(h.published).toHaveLength(2);
  });
});

describe("a saved conversation that was set aside", () => {
  it("is said until dismissed, whatever document takes the page's place", () => {
    const h = subject();
    h.notice.conversationSetAside();
    h.notice.left();
    h.notice.refused("https://ads.example.net/", false);
    const said = h.notice.current()!;
    expect(PageNoticeSchema.parse(said)).toEqual({
      id: said.id,
      kind: "conversation-set-aside",
    });
    expect(h.effects.told).not.toHaveBeenCalled();
    h.answer("dismiss", said.id);
    expect(h.notice.current()).toBeNull();
    expect(h.effects.openExternal).not.toHaveBeenCalled();
    expect(h.effects.told).toHaveBeenCalledOnce();
  });

  it("is told of once the window reads it, and not by another notice", () => {
    const h = subject();
    h.answer("read");
    h.notice.signInFailed();
    h.answer("read");
    h.answer("dismiss", h.notice.current()!.id);
    expect(h.effects.told).not.toHaveBeenCalled();
    h.notice.conversationSetAside();
    expect(h.effects.told).not.toHaveBeenCalled();
    h.answer("read");
    expect(h.effects.told).toHaveBeenCalledOnce();
  });
});

describe("a saved conversation that was not restored", () => {
  it("is said until dismissed, and nothing is told of it", () => {
    const h = subject();
    h.notice.conversationUnread();
    h.notice.left();
    h.notice.refused("https://ads.example.net/", false);
    const said = h.answer("read")!;
    expect(PageNoticeSchema.parse(said)).toEqual({
      id: said.id,
      kind: "conversation-unread",
    });
    h.answer("dismiss", said.id);
    expect(h.notice.current()).toBeNull();
    expect(h.effects.told).not.toHaveBeenCalled();
  });
});

describe("a sign-in page that did not open", () => {
  it("is tried again only when asked, and dismissed otherwise", () => {
    const h = subject();
    h.notice.signInFailed();
    const first = h.notice.current()!;
    expect(first).toEqual({ id: first.id, kind: "sign-in-failed" });
    h.answer("again", first.id);
    expect(h.effects.again).toHaveBeenCalledOnce();
    expect(h.notice.current()).toBeNull();
    h.notice.signInFailed();
    h.answer("dismiss", h.notice.current()!.id);
    expect(h.notice.current()).toBeNull();
    expect(h.published.at(-1)).toBeNull();
    expect(h.effects.again).toHaveBeenCalledOnce();
  });

  it("stays while trying again could not be done", () => {
    const h = subject();
    h.effects.again.mockReturnValue(false);
    h.notice.signInFailed();
    const { id } = h.notice.current()!;
    h.answer("again", id);
    expect(h.notice.current()).toMatchObject({ id });
  });

  it("answers a read and refuses anything else", () => {
    const h = subject();
    h.notice.signInFailed();
    expect(h.answer("read")).toBe(h.notice.current());
    expect(h.answer("launch", 1)).toBe(h.notice.current());
    expect(h.effects.again).not.toHaveBeenCalled();
  });
});
