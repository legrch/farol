import { describe, expect, it } from "vitest";
import type { ReadConversationView } from "../../../../../src/pkg/product-settings/conversation";
import { followable, observable, offered } from "./model";

const view = {
  released: false,
  followReady: true,
  hasResult: true,
  deliveryAcknowledged: false,
  result: { code: "", acknowledged: false },
} as unknown as ReadConversationView;
const ready = {
  view,
  known: true,
  history: [],
  paused: false,
  composing: false,
  text: "Next.",
};

describe("who may act on the current turn", () => {
  it("observes a known turn that is neither released nor unsent", () => {
    expect(observable(view, true, false)).toBe(true);
    expect(observable(view, false, false)).toBe(false);
    expect(observable(view, true, true)).toBe(false);
    expect(observable(null, true, false)).toBe(false);
    expect(observable({ ...view, released: true }, true, false)).toBe(false);
    const unsent = { ...view.result!, code: "SEND_NOT_SENT" };
    expect(observable({ ...view, result: unsent }, true, false)).toBe(false);
  });

  it("offers a result until either acknowledgement is known", () => {
    expect(offered(view)).toBe(true);
    expect(offered({ ...view, deliveryAcknowledged: true })).toBe(false);
    expect(offered({ ...view, hasResult: false })).toBe(false);
  });

  it("follows only a ready turn with a sendable draft under the limit", () => {
    expect(followable(ready)).toBe(true);
    for (const over of [
      { known: false },
      { paused: true },
      { composing: true },
      { text: " " },
      { history: Array.from({ length: 31 }) },
      { view: { ...view, followReady: false } },
    ])
      expect(followable({ ...ready, ...over })).toBe(false);
  });
});
