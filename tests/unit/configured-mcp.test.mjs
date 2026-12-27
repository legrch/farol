import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, expect, it } from "vitest";

import {
  configuredLine,
  configuredMcp,
  mcpWords,
} from "../e2e/lib/configured-mcp.mjs";

let root, engine, quoted;
beforeAll(async () => {
  root = await fs.mkdtemp(path.join(os.tmpdir(), "farol's engine "));
  engine = path.join(root, "farol-backend");
  await fs.writeFile(engine, "");
  quoted = `'${engine.replaceAll("'", String.raw`'\''`)}'`;
});
afterAll(() => fs.rm(root, { recursive: true }));

it("reads every command the engine configures", async () => {
  const { configure } = JSON.parse(
    await fs.readFile("tests/fixtures/tunnel-command.json", "utf8"),
  );
  for (const row of configure)
    expect(mcpWords(configuredLine(row.arguments))).toEqual([
      row.mcp.programPath,
      row.mcp.command,
      "--launch-contract",
      row.mcp.launchContractPath,
    ]);
});

it("takes the whole command of an engine below an apostrophe", async () => {
  const line = `${quoted} 'computer-mcp' '--launch-contract' '/l.json'`;
  expect(await configuredMcp(line, engine)).toEqual({
    command: engine,
    args: ["computer-mcp", "--launch-contract", "/l.json"],
    launchFile: "/l.json",
  });
  for (const wrong of [
    `${line} 'more'`,
    `'/bin/sh' ${line}`,
    `env ${line}`,
    `${line} `,
    line.replace("'computer-mcp'", "computer-mcp"),
    line.replace("'computer-mcp'", "'serve'"),
    line.slice(0, -1),
    `'/bin/sh' 'computer-mcp' '--launch-contract' '/l.json'`,
  ])
    await expect(configuredMcp(wrong, engine), wrong).rejects.toThrow();
});

it("wants the option once, with its value", () => {
  expect(configuredLine(["doctor"])).toBeUndefined();
  expect(configuredLine(["init", "--mcp-command", "a b"])).toBe("a b");
  expect(() => configuredLine(["init", "--mcp-command"])).toThrow();
  expect(() =>
    configuredLine(["--mcp-command", "a", "--mcp-command", "b"]),
  ).toThrow();
});
