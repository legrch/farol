import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import {
  rollbackFarolModelConfigBlock,
  rollbackFarolModelProviderSelection,
} from "./block";
import { FAROL_MODEL_TOKEN_PLACEHOLDER } from "./redact";

const roots: string[] = [];

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function disposableRoot(): Promise<string> {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-model-config-"));
  roots.push(root);
  return root;
}

async function disposableConfig(initial?: string): Promise<string> {
  const configPath = path.join(await disposableRoot(), "config.toml");
  if (initial !== undefined) {
    await fs.writeFile(configPath, initial, { mode: 0o644 });
  }
  return configPath;
}

async function exists(target: string): Promise<boolean> {
  return fs.lstat(target).then(
    () => true,
    () => false,
  );
}

const BLOCK_BEGIN = "# BEGIN FAROL MANAGED BLOCK — do not edit by hand";
const BLOCK_END = "# END FAROL MANAGED BLOCK";
const SELECTION_BEGIN =
  "# BEGIN FAROL MANAGED MODEL_PROVIDER SELECTION — do not edit by hand";
const SELECTION_END = "# END FAROL MANAGED MODEL_PROVIDER SELECTION";

const ENV_KEY = 'env_key = "FAROL_MODEL_TOKEN"';
const TOKEN = 'experimental_bearer_token = "s3cr3t-token"';

/** The provider block as an earlier version wrote it. */
const blockFor = (credential = ENV_KEY, provider = "farol") =>
  [
    BLOCK_BEGIN,
    `[model_providers.${provider}]`,
    'name = "Farol"',
    'base_url = "http://127.0.0.1:54217"',
    credential,
    'wire_api = "responses"',
    "requires_openai_auth = false",
    "request_max_retries = 0",
    "stream_max_retries = 0",
    "stream_idle_timeout_ms = 120000",
    BLOCK_END,
  ].join("\n");

const selectionFor = (provider = "farol", model = "chatgpt") =>
  [
    SELECTION_BEGIN,
    `model_provider = "${provider}"`,
    `model = "${model}"`,
    SELECTION_END,
  ].join("\n");

// What an earlier version did to the file: one region after one separator, the
// former bytes beside it, and a mark on a file that it created.
async function installed(
  configPath: string,
  region: string,
  suffix: string,
  offset: (before: string) => number,
): Promise<void> {
  const before = await fs.readFile(configPath, "utf8").catch(() => null);
  const text = before ?? "";
  if (before === null)
    await fs.writeFile(`${configPath}.farol-created`, "", { mode: 0o600 });
  await fs.writeFile(`${configPath}${suffix}`, text, { mode: 0o600 });
  const at = offset(text);
  await fs.writeFile(
    configPath,
    `${text.slice(0, at)}${at === 0 ? "" : "\n"}${region}\n${text.slice(at)}`,
  );
}

const installBlock = (configPath: string, block = blockFor()) =>
  installed(configPath, block, ".farol-backup", (text) => text.length);

// In front of the first table, and never inside the provider block.
const installSelection = (configPath: string, selection = selectionFor()) =>
  installed(configPath, selection, ".farol-selection-backup", (text) => {
    const block = text.indexOf(BLOCK_BEGIN);
    const table = text.search(/^\[/mu);
    const candidates = [
      ...(table === -1 ? [] : [table]),
      ...(block === -1 ? [] : [Math.max(0, block - 1)]),
    ];
    return candidates.length === 0 ? text.length : Math.min(...candidates);
  });

describe("the managed provider block of an earlier version", () => {
  it("goes with its selection under any provider name, and foreign text stays", async () => {
    const unrelated = '[unrelated]\nlabel = "legacy-route/chatgpt"\n';
    const configPath = await disposableConfig(unrelated);
    await installBlock(configPath, blockFor(ENV_KEY, "legacy_provider"));
    await installSelection(
      configPath,
      selectionFor("legacy_provider", "legacy-route/chatgpt"),
    );
    await rollbackFarolModelProviderSelection(configPath);
    await rollbackFarolModelConfigBlock(configPath);
    expect(await fs.readFile(configPath, "utf8")).toBe(unrelated);
  });

  it("leaves a file with no trailing newline, and a CRLF file, byte for byte", async () => {
    for (const before of ["a = 1", "a = 1\r\nb = 2\r\n"]) {
      const configPath = await disposableConfig(before);
      await installBlock(configPath);
      expect(await fs.readFile(configPath, "utf8")).toBe(
        `${before}\n${blockFor()}\n`,
      );
      await rollbackFarolModelConfigBlock(configPath);
      expect(await fs.readFile(configPath, "utf8")).toBe(before);
    }
  });

  it("refuses a symlinked config.toml with a closed status and never writes through it", async () => {
    const root = await disposableRoot();
    const target = path.join(root, "real.toml");
    const held = `[unrelated]\nfoo = 1\n\n${blockFor()}\n`;
    await fs.writeFile(target, held, { mode: 0o600 });
    const configPath = path.join(root, "config.toml");
    await fs.symlink(target, configPath);

    expect((await rollbackFarolModelConfigBlock(configPath)).status).toBe(
      "symlink",
    );
    expect((await rollbackFarolModelProviderSelection(configPath)).status).toBe(
      "symlink",
    );
    expect((await fs.lstat(configPath)).isSymbolicLink()).toBe(true);
    expect(await fs.readFile(target, "utf8")).toBe(held);
  });

  it("never takes the token out of a file behind a symlink planted at the backup path", async () => {
    const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
    await installBlock(configPath, blockFor(TOKEN));
    const held = await fs.readFile(configPath, "utf8");
    const victim = path.join(path.dirname(configPath), "victim");
    await fs.writeFile(victim, held, { mode: 0o600 });
    await fs.rm(`${configPath}.farol-backup`);
    await fs.symlink(victim, `${configPath}.farol-backup`);

    expect((await rollbackFarolModelConfigBlock(configPath)).status).toBe(
      "restored",
    );
    expect(await fs.readFile(victim, "utf8")).toBe(held);
    expect(
      (await fs.lstat(`${configPath}.farol-backup`)).isSymbolicLink(),
    ).toBe(true);
    // No stray temporary file is left behind.
    expect(
      (await fs.readdir(path.dirname(configPath))).filter((name) =>
        name.endsWith(".tmp"),
      ),
    ).toEqual([]);
  });

  // A file that a write left whose process died a while ago.
  async function leave(target: string, contents: string, secondsAgo = 61) {
    await fs.writeFile(target, contents, { mode: 0o600 });
    const then = Date.now() / 1000 - secondsAgo;
    await fs.utimes(target, then, then);
  }

  it("leaves a write of another Farol alone and says that a copy stays", async () => {
    const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
    await fs.chmod(configPath, 0o600);
    await installBlock(configPath, blockFor(TOKEN));
    const written = path.join(
      path.dirname(configPath),
      ".config.toml.0f8fad5b-d9cb-469f-a165-70867728950e.tmp",
    );
    await leave(written, "s3cr3t-token", 0);
    await expect(rollbackFarolModelConfigBlock(configPath)).rejects.toThrow(
      "may still be in use",
    );
    expect(await exists(written)).toBe(true);
    expect(await fs.readFile(configPath, "utf8")).not.toContain("s3cr3t-token");

    await leave(written, "s3cr3t-token");
    expect((await rollbackFarolModelConfigBlock(configPath)).status).toBe(
      "not_present",
    );
    expect(await exists(written)).toBe(false);
  });

  it("removes every other copy of the token when one stays", async () => {
    const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
    await fs.chmod(configPath, 0o600);
    await installBlock(configPath, blockFor(TOKEN));
    const held = await fs.readFile(configPath, "utf8");
    const beside = (name: string) => path.join(path.dirname(configPath), name);
    // The first look meets a file it may not touch, and one backup is no file.
    await leave(
      beside(".config.toml.0f8fad5b-d9cb-469f-a165-70867728950e.tmp"),
      held,
      0,
    );
    const later = beside(
      ".config.toml.7c9e6679-7425-40de-944b-e07fc1f90ae7.tmp",
    );
    await leave(later, held);
    await fs.rm(`${configPath}.farol-backup`);
    await fs.mkdir(`${configPath}.farol-backup`);
    const backup = `${configPath}.farol-selection-backup`;
    await fs.writeFile(backup, held, { mode: 0o600 });

    await expect(rollbackFarolModelConfigBlock(configPath)).rejects.toThrow(
      "may still be in use",
    );
    expect(await exists(later)).toBe(false);
    expect(await fs.readFile(backup, "utf8")).not.toContain("s3cr3t-token");
  });

  it("removes the copies of the token that earlier writes left when it is rolled back", async () => {
    const before = "[unrelated]\nfoo = 1\n";
    const configPath = await disposableConfig(before);
    await fs.chmod(configPath, 0o600);
    await installBlock(configPath, blockFor(TOKEN));
    const root = path.dirname(configPath);
    const held = await fs.readFile(configPath, "utf8");
    const died = "0f8fad5b-d9cb-469f-a165-70867728950e";
    const left = ["config.toml", "config.toml.farol-backup"].map((name) =>
      path.join(root, `.${name}.${died}.tmp`),
    );
    const foreign = path.join(root, `.other.toml.${died}.tmp`);
    for (const target of [...left, foreign]) await leave(target, held);
    // As a version before this one wrote it.
    await fs.writeFile(`${configPath}.farol-selection-backup`, held, {
      mode: 0o600,
    });

    expect((await rollbackFarolModelConfigBlock(configPath)).status).toBe(
      "restored",
    );
    expect(await fs.readFile(configPath, "utf8")).toBe(before);
    const holding = [];
    for (const name of await fs.readdir(root))
      if (
        (await fs.readFile(path.join(root, name), "utf8")).includes(
          "s3cr3t-token",
        )
      )
        holding.push(name);
    expect(holding).toEqual([path.basename(foreign)]);
    // The rest of a backup is the owner's own text, as it stood.
    const backup = await fs.readFile(
      `${configPath}.farol-selection-backup`,
      "utf8",
    );
    expect(backup).toContain(FAROL_MODEL_TOKEN_PLACEHOLDER);
    expect(backup).toContain(before);
  });

  it.skipIf(process.geteuid?.() === 0)(
    "does not call the block removed while a copy of the token stays",
    async () => {
      const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
      const root = path.dirname(configPath);
      const stays = path.join(
        root,
        ".config.toml.0f8fad5b-d9cb-469f-a165-70867728950e.tmp",
      );
      await leave(stays, "s3cr3t-token");
      await fs.chmod(root, 0o500);
      try {
        await expect(rollbackFarolModelConfigBlock(configPath)).rejects.toThrow(
          /EACCES|EPERM/u,
        );
      } finally {
        await fs.chmod(root, 0o700);
      }
      expect((await rollbackFarolModelConfigBlock(configPath)).status).toBe(
        "not_present",
      );
      expect(await exists(stays)).toBe(false);
    },
  );

  it("rollback restores the exact previous bytes and mode", async () => {
    const before = "[unrelated]\nfoo = 1\n";
    const configPath = await disposableConfig(before);
    await fs.chmod(configPath, 0o640);
    const beforeMode = (await fs.stat(configPath)).mode & 0o777;

    await installBlock(configPath);
    expect(await fs.readFile(configPath, "utf8")).not.toBe(before);

    const rollback = await rollbackFarolModelConfigBlock(configPath);
    expect(rollback.status).toBe("restored");
    expect(await fs.readFile(configPath, "utf8")).toBe(before);
    expect((await fs.stat(configPath)).mode & 0o777).toBe(beforeMode);
  });

  it("rollback removes the file entirely when it did not exist before", async () => {
    const configPath = path.join(await disposableRoot(), "config.toml");

    await installBlock(configPath);
    expect(await exists(configPath)).toBe(true);

    await rollbackFarolModelConfigBlock(configPath);
    await expect(fs.stat(configPath)).rejects.toThrow();
  });

  it("rollback removes exactly the managed region and keeps what the owner added afterwards (P2-3)", async () => {
    const before = "[unrelated]\nfoo = 1\n";
    const configPath = await disposableConfig(before);
    await installBlock(configPath);
    const ownerAddition = '[mcp_servers.x]\ncommand = "y"\n';
    await fs.appendFile(configPath, ownerAddition);

    const rollback = await rollbackFarolModelConfigBlock(configPath);
    expect(rollback.status).toBe("restored");
    expect(await fs.readFile(configPath, "utf8")).toBe(
      `${before}${ownerAddition}`,
    );
  });

  it("rollback never restores from the backup: a tampered backup changes nothing about the result (P2-3)", async () => {
    const before = "[unrelated]\nfoo = 1\n";
    const configPath = await disposableConfig(before);
    await installBlock(configPath);
    await fs.writeFile(`${configPath}.farol-backup`, "[tampered]\nx = 1\n", {
      mode: 0o600,
    });

    const rollback = await rollbackFarolModelConfigBlock(configPath);
    expect(rollback.status).toBe("restored");
    expect(await fs.readFile(configPath, "utf8")).toBe(before);
  });

  it("refuses to roll back when the END marker is missing, leaving the file unchanged (P2-3)", async () => {
    const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
    await installBlock(configPath);
    const torn = (await fs.readFile(configPath, "utf8")).replace(
      `${BLOCK_END}\n`,
      "",
    );
    await fs.writeFile(configPath, torn);

    const rollback = await rollbackFarolModelConfigBlock(configPath);
    expect(rollback.status).toBe("malformed");
    expect(await fs.readFile(configPath, "utf8")).toBe(torn);
  });

  it("refuses a marker that was moved off its own line or duplicated", async () => {
    const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
    await installBlock(configPath);
    const applied = await fs.readFile(configPath, "utf8");

    await fs.writeFile(
      configPath,
      applied.replace(`\n${BLOCK_BEGIN}`, ` ${BLOCK_BEGIN}`),
    );
    expect((await rollbackFarolModelConfigBlock(configPath)).status).toBe(
      "malformed",
    );

    await fs.writeFile(configPath, `${applied}${BLOCK_BEGIN}\n`);
    expect((await rollbackFarolModelConfigBlock(configPath)).status).toBe(
      "malformed",
    );
  });

  it("reports not_present when nothing has been applied yet", async () => {
    const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
    const rollback = await rollbackFarolModelConfigBlock(configPath);
    expect(rollback.status).toBe("not_present");
    expect(await fs.readFile(configPath, "utf8")).toBe(
      "[unrelated]\nfoo = 1\n",
    );
  });
});

describe("the managed provider selection of an earlier version", () => {
  it("rollback removes exactly the selection region without touching the provider block", async () => {
    const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
    await installBlock(configPath);
    const withBlockOnly = await fs.readFile(configPath, "utf8");

    await installSelection(configPath);
    expect(await fs.readFile(configPath, "utf8")).not.toBe(withBlockOnly);

    const rollback = await rollbackFarolModelProviderSelection(configPath);
    expect(rollback.status).toBe("restored");
    expect(await fs.readFile(configPath, "utf8")).toBe(withBlockOnly);
    expect(await fs.readFile(configPath, "utf8")).toContain(
      "[model_providers.farol]",
    );
  });

  it("both regions roll back to the exact pre-Farol bytes in either order, or to no file at all", async () => {
    const before = "[unrelated]\nfoo = 1\n";
    for (const selectionFirst of [true, false]) {
      const configPath = await disposableConfig(before);
      await installBlock(configPath);
      await installSelection(configPath);
      if (selectionFirst) {
        await rollbackFarolModelProviderSelection(configPath);
        await rollbackFarolModelConfigBlock(configPath);
      } else {
        await rollbackFarolModelConfigBlock(configPath);
        await rollbackFarolModelProviderSelection(configPath);
      }
      expect(await fs.readFile(configPath, "utf8")).toBe(before);
    }

    const created = path.join(await disposableRoot(), "config.toml");
    await installBlock(created);
    await installSelection(created);
    await rollbackFarolModelProviderSelection(created);
    await rollbackFarolModelConfigBlock(created);
    expect(await exists(created)).toBe(false);
  });

  it("stays, lifted out of the provider block that an early build put it in", async () => {
    const block = blockFor().split("\n");
    const nested = [
      block[0],
      "",
      selectionFor(),
      "",
      ...block.slice(1),
      "",
    ].join("\n");
    const configPath = await disposableConfig(nested);
    expect((await rollbackFarolModelConfigBlock(configPath)).status).toBe(
      "restored",
    );
    expect(await fs.readFile(configPath, "utf8")).toBe(`${selectionFor()}\n`);

    const behind = await disposableConfig(`a = 1\n${nested}b = 2\n`);
    await rollbackFarolModelConfigBlock(behind);
    expect(await fs.readFile(behind, "utf8")).toBe(
      `a = 1\n${selectionFor()}\nb = 2\n`,
    );
    await rollbackFarolModelProviderSelection(behind);
    expect(await fs.readFile(behind, "utf8")).toBe("a = 1\nb = 2\n");
  });

  it("reports not_present when nothing has been applied yet", async () => {
    const configPath = await disposableConfig("[unrelated]\nfoo = 1\n");
    const rollback = await rollbackFarolModelProviderSelection(configPath);
    expect(rollback.status).toBe("not_present");
  });
});

describe("Farol Model rollback never joins owner lines", () => {
  it("keeps both owner lines when the owner removed the blank separator before the block", async () => {
    const configPath = await disposableConfig("a = 1\n");
    await installBlock(configPath);
    const applied = await fs.readFile(configPath, "utf8");
    const edited = applied.replace("a = 1\n\n", "a = 1\n") + "b = 2\n";
    await fs.writeFile(configPath, edited);

    const rollback = await rollbackFarolModelConfigBlock(configPath);
    expect(rollback.status).toBe("restored");
    expect(await fs.readFile(configPath, "utf8")).toBe("a = 1\nb = 2\n");
  });

  it("keeps both owner lines when the selection is removed", async () => {
    const configPath = await disposableConfig("a = 1\n[unrelated]\nb = 2\n");
    await installSelection(configPath);
    const applied = await fs.readFile(configPath, "utf8");
    await fs.writeFile(
      configPath,
      applied.replace(/\n\n(# BEGIN FAROL MANAGED MODEL)/u, "\n$1"),
    );
    const rollback = await rollbackFarolModelProviderSelection(configPath);
    expect(rollback.status).toBe("restored");
    const restored = await fs.readFile(configPath, "utf8");
    expect(restored).not.toContain("a = 1[unrelated]");
    expect(restored).toContain("a = 1\n[unrelated]\nb = 2\n");
  });
});
