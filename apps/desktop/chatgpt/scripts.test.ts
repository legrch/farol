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
  dismissInstantPowerPickerScript:
    "199e5a4418ab6668b653735038470e786b1fd7ce2558f9eb01e0ac51dcea5ddb",
  focusInstantPowerSliderScript:
    "ae8aeccf259a258e89ec817fdf41bda43dd053e68284deab5dd0a036086745ad",
  instantModelLabelPattern:
    "943e8e6f467c1c76e5aa90957ade135275a250036c2382718be51aa4934184ce",
  lowerInstantPowerSliderScript:
    "f9beeeed37222bd172e0357a76db9c365ac983a1381c697c4bdf61851c732cdd",
  openInstantPowerPickerScript:
    "e6d934185bf457a79b1e9e476380682783477d1af228b465746548bcb9012b38",
  openTemporaryPersonalizationScript:
    "92ad5a2d24aafa0e1a440640c46fc2977e896334082ce5633b153b66f888de42",
  readinessProbe:
    "ce41b74cbdbc9440798e321666225180c7b51ff8559ca5df6dbc54ac877c8c44",
  selectTemporaryPersonalizationScript:
    "f55e8364781ff44ae5c9d0de341bbc89bfab313104b1a8f53c5421598771084f",
  temporaryInstantProfileProbe:
    "179d9ad16a895f9f3d162c8458ee3cda981b6995c9a22f65df1268c57175cd21",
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
  act2: () =>
    scripts.activateTaskScript(href, "Farol", true, true, "farol test"),
  probe1: () => scripts.taskProbeScript("p", ["a", "b"]),
  probe2: () =>
    scripts.taskProbeScript(
      "p",
      ["a"],
      { semantic: true, userId: "u", assistantId: "a" },
      "Farol",
    ),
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
  act2: "7ae300d894a8d66f3d517ba09c315167283a0e72a3a29fc7ac4981653dbc7105",
  probe1: "636d4d065f23242cfecae36c46d19dfc9c76172140be3bfa0d54def7f26dbaff",
  probe2: "fce32d97548d3bdcd8447683eb3083ad79aff73859fe8cd6f9ab89a8ace55eb0",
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
