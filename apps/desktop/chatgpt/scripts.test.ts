import crypto from "node:crypto";
import { describe, expect, it } from "vitest";
import * as scripts from "./scripts";

// The page scripts are source text injected into the ChatGPT page. These
// digests were taken from the scripts as they were defined inside
// route.ts, so they pin the text byte for byte across the move. A
// deliberate script change updates the digest in the same commit.
const digest = (text: string): string =>
  crypto.createHash("sha256").update(text).digest("hex");

const href = "https://chatgpt.com/c/x";

const exportedText: Readonly<Record<string, string>> = {
  readinessProbe:
    "ce41b74cbdbc9440798e321666225180c7b51ff8559ca5df6dbc54ac877c8c44",
};

const builtText: Readonly<Record<string, () => string>> = {
  collapse: () => scripts.collapseChatGptSidebarScript(),
  bind1: () => scripts.bindChatGptAppScript("Farol", href),
  bind2: () => scripts.bindChatGptAppScript("Farol", href, true),
  verify: () => scripts.verifyChatGptAppScript("Farol", href),
  gate: () => scripts.installManualAppGateScript("Farol"),
  prep1: () => scripts.prepareTaskScript("hello `x` ${y}", href),
  prep2: () =>
    scripts.prepareTaskScript(
      "hello",
      href,
      "Farol",
      { deadlineAt: 5000, budgetMs: 5000 },
      true,
    ),
  act1: () => scripts.activateTaskScript(href),
};

const builtDigests: Readonly<Record<string, string>> = {
  collapse: "1e54a77ba9d64ad187edc5b25b56cf35ef4f016c4b3b8da154b502e42e5aa524",
  bind1: "012722d0b445ccd5f7d7dedc4f28f632c2e724f7a15e23e71e8dda462301895a",
  bind2: "00900ef9b280dc1595b2151e8785120445ccfc9bd2c5c2527023549e63746ec8",
  verify: "414739f9c4f419c160a0a292448a94e3ba1d69f97ae0213fedbeb0943b39c647",
  gate: "28fed5ba5ffb16fea99b008af119e001a8a8d882a046410eb4ce08949b2a089f",
  prep1: "937957211a45635b7f799b78b17ac3a70f76363998e33384f7161357f38db20a",
  prep2: "52b7c4741b5ff76d0d0a5dae7cfe2a17778d9681c507297a20d897d2ff213de1",
  act1: "3036bb089f5bfb031d642e0aa158878650ee75ea8b266bb0568bd19c4a09e273",
};

describe("page scripts", () => {
  it.each(Object.keys(exportedText))("keeps the text of %s", (name) => {
    const value = (scripts as unknown as Record<string, unknown>)[name];
    expect(digest(String(value))).toBe(exportedText[name]);
  });

  it.each(Object.keys(builtDigests))("keeps the built text of %s", (name) => {
    expect(digest(builtText[name]?.() ?? "missing")).toBe(builtDigests[name]);
  });
});
