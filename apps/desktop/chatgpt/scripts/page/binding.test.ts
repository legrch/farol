import { expect, it } from "vitest";
import { runInNewContext } from "node:vm";
import { bindChatGptAppScript, verifyChatGptAppScript } from "./binding";

it("rejects a replaced document before looking for app controls", async () => {
  for (const script of [bindChatGptAppScript, verifyChatGptAppScript]) {
    expect(
      await runInNewContext(script("Farol", "first"), {
        location: { href: "second" },
      }),
    ).toEqual({ state: "navigated" });
  }
});
