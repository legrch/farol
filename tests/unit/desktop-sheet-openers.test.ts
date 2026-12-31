import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { sheets } from "../../apps/desktop/renderer/navigation/destinations";

// Every name an overlay() call of the renderer's own source passes: what a
// control or an action can open.
function opened(): Set<string> {
  const root = path.resolve(import.meta.dirname, "../../apps/desktop/renderer");
  const names = readdirSync(root, { recursive: true, encoding: "utf8" })
    .filter((file) => /(?<!\.test)\.tsx?$/u.test(file))
    .flatMap((file) => [
      ...readFileSync(path.join(root, file), "utf8").matchAll(
        /\.overlay\(([^()]*)\)/gu,
      ),
    ])
    .flatMap((call) => [...call[1]!.matchAll(/"([a-z-]+)"/gu)])
    .map((name) => name[1]!);
  return new Set(names);
}

// The sheets no control opens: only tests reach them (docs/reference/reachable.md).
const closedSheets = ["chat-conversations", "activity"];

describe("renderer sheets", () => {
  it("has an opener for every sheet that is not listed as closed", () => {
    const names = opened();
    expect(sheets.filter((sheet) => !names.has(sheet))).toEqual(closedSheets);
  });
});
