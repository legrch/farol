import { describe, expect, it } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import { connectAgain } from "./connect";

describe("connecting again after a folder check", () => {
  it("keeps only a refused start, and tells the page", async () => {
    const w = folderWindow();
    let heard = 0;
    w.flow.subscribe(() => heard++);
    w.answers["connector.start"] = () => ({ state: "refused", code: "NO" });
    await connectAgain(w.port);
    expect(w.flow.connectRefused).toMatchObject({ code: "NO" });
    w.answers["connector.start"] = () => ({ state: "unknown", code: null });
    await connectAgain(w.port);
    expect(w.flow.connectRefused).toBeNull();
    expect(w.sent).toEqual(["connector.start", "connector.start"]);
    expect(heard).toBe(2);
  });
});
