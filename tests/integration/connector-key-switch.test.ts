// The connector key over the real core, which alone holds it: it crosses the
// private pipe once and is then found in its own file and nowhere else.
import { randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ProductSettingsStore } from "../../apps/desktop/configuration/product";
import { RuledConfigurationService } from "../support/rules";

// An invented value in the shape of a key: no account accepts it.
const MARKER = "fixture-runtime-key-marker-0000000000";

const roots: string[] = [];
const services: RuledConfigurationService[] = [];
afterEach(async () => {
  vi.restoreAllMocks();
  for (const service of services.splice(0)) await service.stopCore();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

/** Every file under a directory, as text. */
async function files(directory: string): Promise<Map<string, string>> {
  const found = new Map<string, string>();
  for (const entry of await fs.readdir(directory, {
    recursive: true,
    withFileTypes: true,
  })) {
    if (!entry.isFile()) continue;
    const file = path.join(entry.parentPath, entry.name);
    found.set(file, await fs.readFile(file, "latin1"));
  }
  return found;
}

describe("the connector key over the real core", () => {
  it("is kept in its file and written nowhere else", async () => {
    const base = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-key-switch-")),
    );
    roots.push(base);
    const state = path.join(base, "farol-state");
    const key = path.join(
      base,
      "farol-private",
      "secure-mcp-connector",
      "control-plane-api-key",
    );
    const said: unknown[] = [];
    for (const level of ["log", "info", "warn", "error", "debug"] as const)
      vi.spyOn(console, level).mockImplementation((...line: unknown[]) => {
        said.push(line);
      });
    let diagnostics = "";
    const served = async () => {
      const service = new RuledConfigurationService(
        new ProductSettingsStore({ root: state }),
      );
      services.push(service);
      await service.initialize();
      (
        service.core!.client as unknown as {
          child: { stderr: NodeJS.ReadableStream };
        }
      ).child.stderr.on("data", (data: Buffer) => {
        diagnostics += data.toString("latin1");
      });
      return service;
    };
    const service = await served();
    const answers: unknown[] = [];
    const configure = async (value: string) => {
      const reply = await service.custody("configure", {
        tunnelId: "tunnel_fixture",
        key: value,
        reserved: true,
        running: false,
        unresolved: false,
      });
      answers.push(reply);
      return reply.answer;
    };
    const tunnel = () =>
      service.core!.client.request(
        "computer.tunnel.configure",
        {
          host: { root: path.join(base, "connector"), home: base, temp: base },
          executable: { path: "/absent/tunnel-client", sha256: "a".repeat(64) },
          tunnelId: "tunnel_fixture",
          electron: "/absent/electron",
          entry: "/absent/entry",
          launchContract: "/absent/contract",
        },
        { id: randomUUID(), operationId: randomUUID() },
      );

    // Without a saved key the tunnel owner is not asked to configure anything.
    await expect(tunnel()).resolves.toMatchObject({
      status: "refused",
      code: "CONNECTOR_CREDENTIAL_REQUIRED",
    });
    // Another holds the authority, whatever the request says of it.
    const ask = (method: "hold" | "release", body: Record<string, string>) =>
      service.core!.client.request(`computer.authority.${method}`, body, {
        id: randomUUID(),
        operationId: randomUUID(),
      });
    const held = await ask("hold", { kind: "update" });
    expect(held.data).toMatchObject({ status: "done" });
    await expect(configure(MARKER)).resolves.toMatchObject({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    await ask("release", { id: (held.data as { id: string }).id });
    await expect(configure(`${MARKER} spaced`)).resolves.toMatchObject({
      status: "refused",
      code: "SETTINGS_INPUT_INVALID",
    });
    await expect(fs.stat(key)).rejects.toMatchObject({ code: "ENOENT" });
    await expect(configure(MARKER)).resolves.toMatchObject({
      status: "done",
      recovery: null,
    });
    expect(await fs.readFile(key, "utf8")).toBe(MARKER);

    // Another core over the same directories finds the key and retains nothing.
    const profile = await files(service.core!.profileRoot);
    await service.stopCore();
    const next = await served();
    const settled = await next.custody("settle", {});
    answers.push(settled);
    expect(settled.answer).toMatchObject({ status: "done", stored: true });
    expect(next.snapshot()).toMatchObject({
      settings: { connectors: { secureMcp: { credential: "stored" } } },
    });

    const kept = new Map([
      ...profile,
      ...(await files(next.core!.profileRoot)),
      ...(await files(base)),
    ]);
    expect(kept.get(key)).toBe(MARKER);
    kept.delete(key);
    expect(
      [...kept].filter(([, text]) => text.includes(MARKER)).map(([f]) => f),
    ).toEqual([]);
    const told = JSON.stringify([
      answers,
      said,
      diagnostics,
      service.core?.served,
      next.core!.served,
    ]);
    expect(told).not.toContain(MARKER);
    expect(told).not.toContain("control-plane-api-key");
  });
});
