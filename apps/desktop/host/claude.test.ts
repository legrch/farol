import { expect, it } from "vitest";
import { copyClaudeSetup, claudeSetupCommand } from "./claude";

it.each([
  [
    "/Applications/Farol.app/Contents/Resources/app/farol-backend",
    "'/Applications/Farol.app/Contents/Resources/app/farol-backend'",
  ],
  ["/My Apps/Farol Dev/backend", "'/My Apps/Farol Dev/backend'"],
  ["/Sam's Mac/$HOME/'tools", "'/Sam'\\''s Mac/$HOME/'\\''tools'"],
])("quotes %s as a single shell argument", (path, quoted) => {
  expect(claudeSetupCommand(path)).toBe(
    `claude mcp add --transport stdio --scope user farol -- ${quoted} computer-mcp --local claude`,
  );
});

it.each([
  "",
  "bin/backend",
  "/bin/\nbackend",
  "/bin/\0",
  "/bin/\x7f",
  "/bin/\u0085",
])("refuses an unsafe backend path %j", (path) => {
  expect(() => claudeSetupCommand(path)).toThrow();
});

it("copies the setup command only in the installed app", () => {
  const writes: string[] = [];
  const clipboard = {
    writeText(value: string) {
      writes.push(value);
    },
  };
  expect(copyClaudeSetup("dev", "/build", clipboard)).toBe(false);
  expect(copyClaudeSetup("owner-preview", "/App", clipboard)).toBe(false);
  expect(writes).toEqual([]);
  expect(copyClaudeSetup("preview", "/App", clipboard)).toBe(true);
  expect(writes).toEqual([claudeSetupCommand("/App/farol-backend")]);
});
