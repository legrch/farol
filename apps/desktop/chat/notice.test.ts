import { describe, expect, it, vi } from "vitest";
import { createPageNotice } from "./notice";

function subject() {
  const notice = createPageNotice();
  const effects = { openExternal: vi.fn(), again: vi.fn() };
  const published: unknown[] = [];
  notice.follow((next) => published.push(next));
  const answer = (action: string, id?: number) =>
    notice.answer({ action, ...(id === undefined ? {} : { id }) }, effects);
  return { notice, effects, published, answer };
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
    `https://example.com/${"a".repeat(4_096)}`,
  ])("is only named when it is %s", (url) => {
    const h = subject();
    h.notice.refused(url, true);
    const shown = h.notice.current()!;
    expect(shown).toEqual({ id: shown.id, kind: "link-refused" });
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

  it("leaves with the document it was said about", () => {
    const h = subject();
    h.notice.refused("https://example.com/", true);
    h.notice.left();
    expect(h.notice.current()).toBeNull();
    h.notice.left();
    expect(h.published).toHaveLength(2);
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

  it("answers a read and refuses anything else", () => {
    const h = subject();
    h.notice.signInFailed();
    expect(h.answer("read")).toBe(h.notice.current());
    expect(h.answer("launch", 1)).toBe(h.notice.current());
    expect(h.effects.again).not.toHaveBeenCalled();
  });
});
