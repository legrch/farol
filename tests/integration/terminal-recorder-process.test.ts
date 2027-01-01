import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, expect, it } from "vitest";
import { recordTerminal } from "../../apps/desktop/engine/bridge/chat/recorder";

// The real host half against a real child process with real pipes. The child is
// a stand-in for the Go command and proves nothing about its store.
const profile = {
  profileId: "profile",
  root: "/synthetic/profile",
  home: "/synthetic/home",
  device: "1",
  inode: "2",
};
const ack = {
  handoffId: "handoff",
  receiptDigest: "d".repeat(64),
  ackDigest: "a".repeat(64),
};
const observation = {
  ...ack,
  backendGeneration: "generation",
  hostLifetimeId: "host",
  childLaunchId: "child",
  exitCode: "0",
  signal: "",
  forced: false,
};
let directory: string;
beforeEach(async () => {
  directory = await fs.mkdtemp(path.join(os.tmpdir(), "farol-terminal-"));
});
afterEach(() => fs.rm(directory, { recursive: true, force: true }));

// Writes the reply, closes standard output, reads the confirmation to its end,
// keeps it for the test and exits 0 only for an exact echo.
async function child(reply: string, confirm = true) {
  const executable = path.join(directory, "child");
  await fs.writeFile(
    executable,
    `#!${process.execPath}
const fs = require("node:fs");
if (process.argv.at(-1) !== "--receipt-fd=3") process.exit(2);
fs.readFileSync(0);
const reply = ${JSON.stringify(reply)};
fs.writeSync(1, reply);
fs.closeSync(1);
if (!${confirm}) process.exit(1);
const echo = fs.readFileSync(3, "utf8");
fs.writeFileSync(${JSON.stringify(path.join(directory, "echo"))}, echo);
process.exit(echo === reply ? 0 : 1);
`,
    { mode: 0o700 },
  );
  return recordTerminal(executable, profile, observation, ack);
}
const echo = () => fs.readFile(path.join(directory, "echo"), "utf8");

it("returns the exact reply to a real child and resolves", async () => {
  const line = `${JSON.stringify(ack)}\n`;
  await child(line);
  expect(await echo()).toBe(line);
});
it("ends the confirmation empty for another reply", async () => {
  await expect(
    child(`${JSON.stringify({ ...ack, handoffId: "other" })}\n`),
  ).rejects.toMatchObject({ code: "terminal_record_unconfirmed" });
  expect(await echo()).toBe("");
});
it("rejects a child that ends before it reads the confirmation", async () => {
  await expect(child(`${JSON.stringify(ack)}\n`, false)).rejects.toMatchObject({
    code: "terminal_record_unconfirmed",
  });
});
