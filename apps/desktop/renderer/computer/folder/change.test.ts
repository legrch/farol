import { describe, expect, it } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import { STOPPED_BY_OWNER } from "../../../../../src/ui/renderer/cancel";
import { STOP_INTENT } from "../../../../../src/ui/renderer/command-eligibility";
import { beginChange } from "./change";

const start = { kind: "connector.start", resume: true } as const;

describe("a folder change", () => {
  it("hears of a Stop that the owner asked for after it began", () => {
    const w = folderWindow();
    const earlier = { id: STOP_INTENT, state: "applied", code: null };
    w.move({ intents: { [STOP_INTENT]: earlier } });
    const change = beginChange(w.port);
    expect([change.resumes(), change.disconnected()]).toEqual([true, false]);
    const said = (state: string) => {
      w.move({ intents: { [STOP_INTENT]: { ...earlier, state } } });
      return [change.resumes(), change.disconnected()];
    };
    expect(said("pending")).toEqual([true, true]);
    expect(said("refused")).toEqual([true, false]);
    expect(said("unknown")).toEqual([true, true]);
    expect(said("applied")).toEqual([false, true]);
  });

  it("takes only a command that was never sent, or refused, as refused", async () => {
    const w = folderWindow();
    const ask = async (reply: ReturnType<(typeof w.port)["runClassified"]>) =>
      beginChange({ ...w.port, runClassified: () => reply }).access.run(start);
    const answered = (state: "applied" | "refused" | "unknown" | "pending") =>
      Promise.resolve({
        state: "attempted" as const,
        result: { id: "x", state, code: null },
      });
    expect(await ask(Promise.resolve({ state: "not-sent" }))).toBe("refused");
    expect(await ask(answered("refused"))).toBe("refused");
    expect(await ask(answered("applied"))).toBe("applied");
    expect(await ask(answered("unknown"))).toBe("unknown");
    expect(await ask(answered("pending"))).toBe("unknown");
    expect(
      await ask(Promise.resolve({ state: "attempted", result: null })),
    ).toBe("unknown");
  });

  it("remembers a refusal by the owner's Stop", async () => {
    const w = folderWindow();
    w.answers["connector.start"] = () => ({
      state: "refused",
      code: STOPPED_BY_OWNER,
    });
    const change = beginChange(w.port);
    expect(await change.access.run(start)).toBe("refused");
    expect(change.disconnected()).toBe(true);
  });
});
