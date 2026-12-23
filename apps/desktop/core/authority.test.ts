import { describe, expect, it, vi } from "vitest";
import { GoComputerAuthority } from "./authority";
import {
  BridgeError,
  RequestNotSentError,
  type Client,
} from "../bridge/client";
import type {
  ComputerAuthorityPublication,
  Json,
  Outcome,
} from "../bridge/wire";

// Deterministic host/transport conformance only; the separate Go native CLI test
// proves real stores and admission. This fixture owns no native/backend process.
// The publication is Go's: a state of the settings document names it.
const folder = { workspaceId: "00000000-0000-4000-8000-000000000001" };
const computer = { generation: 1, workspaces: [folder] };

async function fixture(fault?: (method: string, result: Outcome) => Outcome) {
  const context = { profileId: "profile", backendGeneration: "backend" };
  const request = vi.fn<Client["request"]>(
    async (method, body, options = {}) => {
      const input = body as Record<string, Json>;
      let data: Json;
      if (method === "computer.settings.snapshot")
        data = {
          publication: input.publication!,
          workspaceId: input.workspaceId!,
          relativePath: input.relativePath!,
          root: { path: "/synthetic/work", device: "1", inode: "2" },
          bytes: 7,
          sha256: "b".repeat(64),
        };
      else if (method === "computer.settings.inspect")
        data = {
          publication: input.publication!,
          workspaceId: input.workspaceId!,
          relativePath: input.relativePath!,
          root: { path: "/synthetic/work", device: "1", inode: "2" },
        };
      else if (method === "computer.settings.list")
        data = {
          publication: input.publication!,
          workspaceId: input.workspaceId!,
          relativePath: input.relativePath!,
          root: { path: "/synthetic/work", device: "1", inode: "2" },
          entries: ["note.md", "folder/"],
          truncated: false,
        };
      else if (method === "computer.settings.search")
        data = {
          publication: input.publication!,
          workspaceId: input.workspaceId!,
          relativePath: input.relativePath!,
          pattern: input.pattern!,
          root: { path: "/synthetic/work", device: "1", inode: "2" },
          matches: [
            { path: "note.md", line: "1", text: "match", truncated: false },
          ],
          resultLimited: false,
          scanLimited: false,
        };
      else
        data = {
          ownerId: "owner-desktop",
          sessionId: input.sessionId!,
          taskId: input.taskId!,
          taskEpoch: "1",
          participantId: "minted-by-go",
          turnId: input.turnId!,
          generation: "1",
          admissionOperationId: options.operationId!,
          storeRevision: "2",
        };
      const result: Outcome = {
        status: "ok",
        requestId: options.id!,
        ...(options.operationId === undefined
          ? {}
          : { operationId: options.operationId }),
        context,
        data,
      };
      return fault ? fault(method, result) : result;
    },
  );
  const bridge = new GoComputerAuthority({ request }, context);
  let published = 0;
  // What a state of the document says is served.
  const serve = (
    served: "none" | "empty" | "granted" = "granted",
    publication?: ComputerAuthorityPublication,
  ) => {
    const next = publication ?? {
      fence: "1",
      storeRevision: "1",
      settingsRevision: "2",
      generation: String(computer.generation),
      approvalDigest: "a".repeat(64),
      publishOperationId: `publish-${++published}`,
    };
    bridge.serve(served, served === "none" ? undefined : next);
    return next;
  };
  return { bridge, request, serve };
}
const intent = {
  sessionId: "session",
  taskId: "task",
  turnId: "turn",
  workspaceIds: ["work"],
};

describe("Go Computer host authority mapping", () => {
  it("lists for Settings under the exact publication without creating a Chat owner", async () => {
    const f = await fixture();
    f.serve();
    const { generation, workspaces } = computer;
    const listed = await f.bridge.listSettings(
      generation,
      workspaces[0]!.workspaceId,
      ".",
    );
    expect(listed.entries).toEqual(["note.md", "folder/"]);
    expect(f.request.mock.calls.map((call) => call[0])).toEqual([
      "computer.settings.list",
    ]);
    expect(f.request.mock.calls[0]![2]?.operationId).toBeUndefined();
    await expect(
      f.bridge.listSettings(generation + 1, workspaces[0]!.workspaceId, "."),
    ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
    expect(f.request).toHaveBeenCalledTimes(1);
    // Actual Chat admission consumes only its own admission receipt. A later
    // owner list neither fabricates nor renews that Chat membership.
    await f.bridge.admitRead(intent);
    await f.bridge.listSettings(generation, workspaces[0]!.workspaceId, ".");
    expect(
      f.request.mock.calls.filter((call) => call[0] === "chat.turn"),
    ).toHaveLength(1);
  });

  it.each(["publication", "workspace", "backend", "operation", "shape"])(
    "fences a crossed Settings %s result without another physical request",
    async (fault) => {
      const f = await fixture((method, result) => {
        if (method !== "computer.settings.list") return result;
        const data = result.data as Record<string, Json>;
        if (fault === "backend")
          return {
            ...result,
            context: { ...result.context, backendGeneration: "other" },
          };
        if (fault === "operation")
          return { ...result, operationId: "unexpected" };
        if (fault === "shape")
          return { ...result, data: { ...data, entries: [42] } };
        return {
          ...result,
          data: {
            ...data,
            ...(fault === "workspace"
              ? { workspaceId: "other" }
              : {
                  publication: {
                    ...(data.publication as Record<string, Json>),
                    settingsRevision: "999",
                  },
                }),
          },
        };
      });
      f.serve();
      const { generation, workspaces } = computer;
      await expect(
        f.bridge.listSettings(generation, workspaces[0]!.workspaceId, "."),
      ).rejects.toMatchObject({ state: "unknown" });
      await expect(
        f.bridge.listSettings(generation, workspaces[0]!.workspaceId, "."),
      ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
      expect(f.request).toHaveBeenCalledTimes(1);
    },
  );

  it("inspects for Settings under the exact publication without creating a Chat owner", async () => {
    const f = await fixture();
    f.serve();
    const { generation, workspaces } = computer;
    const listed = await f.bridge.inspectSettings(
      generation,
      workspaces[0]!.workspaceId,
      ".",
    );
    expect(listed.root).toEqual({
      path: "/synthetic/work",
      device: "1",
      inode: "2",
    });
    expect(listed).not.toHaveProperty("entries");
    expect(f.request.mock.calls.map((call) => call[0])).toEqual([
      "computer.settings.inspect",
    ]);
    expect(f.request.mock.calls[0]![2]?.operationId).toBeUndefined();
    await expect(
      f.bridge.inspectSettings(generation + 1, workspaces[0]!.workspaceId, "."),
    ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
    expect(f.request).toHaveBeenCalledTimes(1);
    // Actual Chat admission consumes only its own admission receipt. A later
    // owner list neither fabricates nor renews that Chat membership.
    await f.bridge.admitRead(intent);
    await f.bridge.inspectSettings(generation, workspaces[0]!.workspaceId, ".");
    expect(
      f.request.mock.calls.filter((call) => call[0] === "chat.turn"),
    ).toHaveLength(1);
  });

  it.each(["publication", "workspace", "backend", "operation", "shape"])(
    "fences a crossed Settings %s result without another physical request",
    async (fault) => {
      const f = await fixture((method, result) => {
        if (method !== "computer.settings.inspect") return result;
        const data = result.data as Record<string, Json>;
        if (fault === "backend")
          return {
            ...result,
            context: { ...result.context, backendGeneration: "other" },
          };
        if (fault === "operation")
          return { ...result, operationId: "unexpected" };
        if (fault === "shape")
          return { ...result, data: { ...data, root: null } };
        return {
          ...result,
          data: {
            ...data,
            ...(fault === "workspace"
              ? { workspaceId: "other" }
              : {
                  publication: {
                    ...(data.publication as Record<string, Json>),
                    settingsRevision: "999",
                  },
                }),
          },
        };
      });
      f.serve();
      const { generation, workspaces } = computer;
      await expect(
        f.bridge.inspectSettings(generation, workspaces[0]!.workspaceId, "."),
      ).rejects.toMatchObject({ state: "unknown" });
      await expect(
        f.bridge.inspectSettings(generation, workspaces[0]!.workspaceId, "."),
      ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
      expect(f.request).toHaveBeenCalledTimes(1);
    },
  );

  it.each(["backpressure", "refused", "unknown", "changed"])(
    "only rechecks a known undispatched inspection: %s",
    async (failure) => {
      const f = await fixture();
      f.serve();
      const { generation, workspaces } = computer;
      const original = f.request.getMockImplementation()!;
      let inspections = 0;
      f.request.mockImplementation(async (method, body, options) => {
        if (method === "computer.settings.inspect") {
          inspections++;
          if (inspections === 1) {
            if (failure === "backpressure") throw new RequestNotSentError();
            throw new BridgeError(
              failure === "changed"
                ? "unavailable"
                : (failure as "refused" | "unknown"),
              failure === "changed"
                ? "computer_publication_unavailable"
                : "WORKSPACE_PATH_REFUSED",
            );
          }
        }
        return original(method, body, options);
      });
      const result = f.bridge.inspectSettings(
        generation,
        workspaces[0]!.workspaceId,
        ".",
      );
      if (failure === "backpressure") {
        await expect(result).resolves.toMatchObject({ relativePath: "." });
        expect(inspections).toBe(2);
      } else {
        await expect(result).rejects.toBeInstanceOf(BridgeError);
        expect(inspections).toBe(1);
      }
      expect(
        f.request.mock.calls.every(
          ([method, , options]) =>
            method !== "computer.settings.inspect" ||
            options?.operationId === undefined,
        ),
      ).toBe(true);
    },
  );

  // Go answers a read that starts just after a withdrawal with a refusal: it
  // claimed nothing, so the next publication and read must still work. An
  // unknown outcome of the same read keeps blocking.
  it.each(["refused", "unknown"] as const)(
    "publishes and reads again after a withdrawn read that is %s",
    async (status) => {
      const f = await fixture();
      f.serve();
      const read = () =>
        f.bridge.listSettings(computer.generation, folder.workspaceId, ".");
      const original = f.request.getMockImplementation()!;
      let withdrawn = false;
      f.request.mockImplementation(async (method, body, options) => {
        const result = await original(method, body, options);
        if (method !== "computer.settings.list" || withdrawn) return result;
        withdrawn = true;
        f.serve("none");
        const { data: _, ...outcome } = result;
        return {
          ...outcome,
          status,
          code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
        };
      });

      await expect(read()).rejects.toMatchObject({
        state: status,
        code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
      });
      f.serve();
      if (status === "unknown")
        await expect(read()).rejects.toMatchObject({
          code: "computer_publication_unavailable",
        });
      else await expect(read()).resolves.toMatchObject({ relativePath: "." });
    },
  );

  it("discards a completed listing if host withdrawal crossed its response", async () => {
    const f = await fixture();
    f.serve();
    const { generation, workspaces } = computer;
    const implementation = f.request.getMockImplementation()!;
    f.request.mockImplementation(async (method, body, options) => {
      const result = await implementation(method, body, options);
      if (method === "computer.settings.list") f.serve("none");
      return result;
    });
    await expect(
      f.bridge.listSettings(generation, workspaces[0]!.workspaceId, "."),
    ).rejects.toMatchObject({ code: "settings_workspace_withdrawn" });
    expect(
      f.request.mock.calls.filter(
        (call) => call[0] === "computer.settings.list",
      ),
    ).toHaveLength(1);
  });

  it.each([
    ["../private"],
    ["."],
    ["../"],
    ["folder/child"],
    ["folder//"],
    ["/"],
    ["back\\slash"],
    ["line\nfeed"],
    ["control\u007f"],
    ["é".repeat(128)],
    ["duplicate", "duplicate"],
    ["collision", "collision/"],
  ])(
    "rejects malformed Settings entries before evidence can be consumed: %j",
    async (...entries) => {
      const f = await fixture((method, result) =>
        method === "computer.settings.list"
          ? {
              ...result,
              data: { ...(result.data as Record<string, Json>), entries },
            }
          : result,
      );
      f.serve();
      const { generation, workspaces } = computer;
      const consumed = vi.fn();
      await expect(
        f.bridge
          .listSettings(generation, workspaces[0]!.workspaceId, ".")
          .then(consumed),
      ).rejects.toMatchObject({
        state: "unknown",
        code: "invalid_settings_workspace_result",
      });
      expect(consumed).not.toHaveBeenCalled();
      await expect(
        f.bridge.listSettings(generation, workspaces[0]!.workspaceId, "."),
      ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
      expect(f.request).toHaveBeenCalledTimes(1);
    },
  );

  it("requires a served publication before admission", async () => {
    const f = await fixture();
    await expect(f.bridge.admitRead(intent)).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(f.request).not.toHaveBeenCalled();
  });

  it("admits one Chat read per publication Go serves", async () => {
    const f = await fixture();
    const publication = f.serve();
    const admitted = await f.bridge.admitRead(intent);
    expect(admitted.participantId).toBe("minted-by-go");
    expect(f.request.mock.calls.map((call) => call[0])).toEqual(["chat.turn"]);
    // The same publication named again by a later state restores nothing.
    f.serve("granted", publication);
    await expect(f.bridge.admitRead(intent)).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(f.request).toHaveBeenCalledTimes(1);
    f.serve();
    await expect(f.bridge.admitRead(intent)).resolves.toMatchObject({
      participantId: "minted-by-go",
    });
  });

  // A slow wait reads only the state after a withdrawal and the publication
  // that followed it, so "none" is never seen: another fence says it.
  it("takes another fence as a withdrawal of the publication it held", async () => {
    const f = await fixture();
    const held = f.serve();
    await f.bridge.admitRead(intent);
    f.serve("granted", { ...held, fence: "3" });
    await expect(f.bridge.admitRead(intent)).resolves.toMatchObject({
      participantId: "minted-by-go",
    });
    expect(f.request).toHaveBeenCalledTimes(2);

    const implementation = f.request.getMockImplementation()!;
    f.request.mockImplementation(async (method, body, options) => {
      const result = await implementation(method, body, options);
      if (method === "computer.settings.list")
        f.serve("granted", { ...held, fence: "5" });
      return result;
    });
    const { generation, workspaces } = computer;
    await expect(
      f.bridge.listSettings(generation, workspaces[0]!.workspaceId, "."),
    ).rejects.toMatchObject({ code: "settings_workspace_withdrawn" });
  });

  // Go refuses an admission before it claims anything: only that admission ends.
  it.each(["before", "during"] as const)(
    "admits under a newer publication served %s a refused admission",
    async (served) => {
      const f = await fixture();
      const publication = f.serve();
      f.request.mockImplementationOnce(async (_method, _body, options = {}) => {
        if (served === "during") f.serve();
        return {
          status: "refused",
          code: "AUTHORITY_EXPIRED",
          requestId: options.id!,
          operationId: options.operationId!,
          context: { profileId: "profile", backendGeneration: "backend" },
        };
      });
      await expect(f.bridge.admitRead(intent)).rejects.toMatchObject({
        state: "refused",
        code: "AUTHORITY_EXPIRED",
      });
      if (served === "before") {
        // The refused publication is spent, also when a later state names it.
        f.serve("granted", publication);
        await expect(f.bridge.admitRead(intent)).rejects.toMatchObject({
          code: "computer_publication_unavailable",
        });
        expect(f.request).toHaveBeenCalledTimes(1);
        f.serve();
      }
      await expect(f.bridge.admitRead(intent)).resolves.toMatchObject({
        participantId: "minted-by-go",
      });
    },
  );

  it.each(["unknown", "unavailable", "crossed", "invalid", "lost"] as const)(
    "keeps blocking after an %s admission",
    async (answer) => {
      const f = await fixture((_method, result) => {
        const { data, ...outcome } = result;
        if (answer === "crossed")
          return { ...outcome, status: "refused", requestId: "other" };
        if (answer === "invalid") return { ...outcome, status: "ok" };
        if (answer === "lost") throw new BridgeError("refused", "lost");
        return { ...outcome, status: answer, code: "owner_outcome_unknown" };
      });
      f.serve();
      await expect(f.bridge.admitRead(intent)).rejects.toBeInstanceOf(
        BridgeError,
      );
      f.serve();
      await expect(f.bridge.admitRead(intent)).rejects.toMatchObject({
        code: "computer_publication_unavailable",
      });
      expect(f.request).toHaveBeenCalledTimes(1);
    },
  );

  it("serves an empty approval to the owner and admits no file read", async () => {
    const f = await fixture();
    f.serve("empty");
    await expect(f.bridge.admitRead(intent)).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(
      f.bridge.settingsMutationPublication(computer.generation),
    ).toMatchObject({ generation: String(computer.generation) });
    expect(f.bridge.settingsReadState(computer.generation)).toBe("available");
    expect(f.request).not.toHaveBeenCalled();
  });
});

describe("Go owner Settings search transport", () => {
  it("uses the exact owner publication and decodes bounded matches without Chat admission", async () => {
    const f = await fixture();
    f.serve();
    const { generation, workspaces } = computer;
    const out = await f.bridge.searchSettings(
      generation,
      workspaces[0]!.workspaceId,
      ".",
      "match",
    );
    expect(out.matches).toEqual([
      { path: "note.md", line: "1", text: "match", truncated: false },
    ]);
    expect(Object.isFrozen(out.matches)).toBe(true);
    expect(f.request.mock.calls.map(([method]) => method)).toEqual([
      "computer.settings.search",
    ]);
    expect(f.request.mock.calls[0]![1]).toMatchObject({
      workspaceId: workspaces[0]!.workspaceId,
      relativePath: ".",
      pattern: "match",
    });
    expect(f.request.mock.calls[0]![2]?.operationId).toBeUndefined();
    await expect(
      f.bridge.searchSettings(
        generation + 1,
        workspaces[0]!.workspaceId,
        ".",
        "match",
      ),
    ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
    expect(f.request).toHaveBeenCalledTimes(1);
  });

  it.each([
    "pattern",
    "path",
    "workspace",
    "publication",
    "backend",
    "request",
    "operation",
    "matches",
    "outside-scope",
    "line",
    "text",
    "match-extra",
    "limit",
  ])(
    "fences crossed or malformed search %s without another native request",
    async (fault) => {
      const f = await fixture((method, out) => {
        if (method !== "computer.settings.search") return out;
        const data = out.data as Record<string, Json>;
        if (fault === "backend")
          return {
            ...out,
            context: { ...out.context, backendGeneration: "other" },
          };
        if (fault === "request") return { ...out, requestId: "other" };
        if (fault === "operation") return { ...out, operationId: "unexpected" };
        const match = {
          path: "note.md",
          line: "1",
          text: "match",
          truncated: false,
        };
        const change =
          fault === "pattern"
            ? { pattern: "other" }
            : fault === "path"
              ? { relativePath: "other" }
              : fault === "workspace"
                ? { workspaceId: "other" }
                : fault === "publication"
                  ? {
                      publication: {
                        ...(data.publication as Record<string, Json>),
                        fence: "999",
                      },
                    }
                  : fault === "matches"
                    ? { matches: {} }
                    : fault === "outside-scope"
                      ? { matches: [{ ...match, path: "../private" }] }
                      : fault === "line"
                        ? { matches: [{ ...match, line: "9007199254740992" }] }
                        : fault === "text"
                          ? { matches: [{ ...match, text: "x".repeat(501) }] }
                          : fault === "match-extra"
                            ? { matches: [{ ...match, extra: true }] }
                            : {
                                matches: Array.from(
                                  { length: 101 },
                                  () => match,
                                ),
                              };
        return { ...out, data: { ...data, ...change } as Json };
      });
      f.serve();
      const { generation, workspaces } = computer;
      await expect(
        f.bridge.searchSettings(
          generation,
          workspaces[0]!.workspaceId,
          ".",
          "match",
        ),
      ).rejects.toMatchObject({ state: "unknown" });
      await expect(
        f.bridge.searchSettings(
          generation,
          workspaces[0]!.workspaceId,
          ".",
          "match",
        ),
      ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
      expect(f.request).toHaveBeenCalledTimes(1);
    },
  );

  it("discards search output when withdrawal crosses the reply", async () => {
    const f = await fixture();
    f.serve();
    const { generation, workspaces } = computer;
    const original = f.request.getMockImplementation()!;
    f.request.mockImplementation(async (method, body, options) => {
      const out = await original(method, body, options);
      if (method === "computer.settings.search") f.serve("none");
      return out;
    });
    await expect(
      f.bridge.searchSettings(
        generation,
        workspaces[0]!.workspaceId,
        ".",
        "match",
      ),
    ).rejects.toMatchObject({ code: "settings_workspace_withdrawn" });
    expect(
      f.request.mock.calls.filter(
        ([method]) => method === "computer.settings.search",
      ),
    ).toHaveLength(1);
  });

  it("refuses an invalid request before transport", async () => {
    const f = await fixture();
    f.serve();
    const { generation, workspaces } = computer;
    await expect(
      f.bridge.searchSettings(generation, workspaces[0]!.workspaceId, ".", ""),
    ).rejects.toMatchObject({ state: "refused" });
    expect(f.request).not.toHaveBeenCalled();
  });
});

describe("Go owner Settings snapshot transport", () => {
  it("reads only full-byte metadata without Chat admission or an effect ID", async () => {
    const f = await fixture();
    f.serve();
    const { generation, workspaces } = computer;
    const out = await f.bridge.snapshotSettings(
      generation,
      workspaces[0]!.workspaceId,
      "note.md",
    );
    expect(out).toMatchObject({ bytes: 7, sha256: "b".repeat(64) });
    expect(out).not.toHaveProperty("text");
    expect(f.request.mock.calls.map((call) => call[0])).toEqual([
      "computer.settings.snapshot",
    ]);
    expect(f.request.mock.calls[0]![2]?.operationId).toBeUndefined();
    await expect(
      f.bridge.snapshotSettings(
        generation + 1,
        workspaces[0]!.workspaceId,
        "note.md",
      ),
    ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
    expect(f.request).toHaveBeenCalledTimes(1);
  });
  it.each([
    "bytes",
    "sha",
    "text",
    "page",
    "path",
    "workspace",
    "publication",
    "backend",
    "request",
    "operation",
  ])(
    "fences malformed/crossed snapshot %s without another read",
    async (fault) => {
      const f = await fixture((method, out) => {
        if (method !== "computer.settings.snapshot") return out;
        const data = out.data as Record<string, Json>;
        if (fault === "backend")
          return {
            ...out,
            context: { ...out.context, backendGeneration: "other" },
          };
        if (fault === "request") return { ...out, requestId: "other" };
        if (fault === "operation") return { ...out, operationId: "unexpected" };
        return {
          ...out,
          data: {
            ...data,
            ...(fault === "bytes"
              ? { bytes: 262145 }
              : fault === "sha"
                ? { sha256: "invalid" }
                : fault === "text"
                  ? { text: "must not leave Go" }
                  : fault === "page"
                    ? { page: {} }
                    : fault === "path"
                      ? { relativePath: "other" }
                      : fault === "workspace"
                        ? { workspaceId: "other" }
                        : {
                            publication: {
                              ...(data.publication as Record<string, Json>),
                              fence: "999",
                            },
                          }),
          },
        };
      });
      f.serve();
      const { generation, workspaces } = computer;
      await expect(
        f.bridge.snapshotSettings(
          generation,
          workspaces[0]!.workspaceId,
          "note.md",
        ),
      ).rejects.toMatchObject({ state: "unknown" });
      await expect(
        f.bridge.snapshotSettings(
          generation,
          workspaces[0]!.workspaceId,
          "note.md",
        ),
      ).rejects.toMatchObject({ code: "computer_publication_unavailable" });
      expect(f.request).toHaveBeenCalledTimes(1);
    },
  );
  it("refuses snapshot disclosure if withdrawal crosses the awaited reply", async () => {
    const f = await fixture();
    f.serve();
    const { generation, workspaces } = computer;
    const original = f.request.getMockImplementation()!;
    f.request.mockImplementation(async (method, body, options) => {
      const out = await original(method, body, options);
      if (method === "computer.settings.snapshot") f.serve("none");
      return out;
    });
    await expect(
      f.bridge.snapshotSettings(
        generation,
        workspaces[0]!.workspaceId,
        "note.md",
      ),
    ).rejects.toMatchObject({ code: "settings_workspace_withdrawn" });
    expect(
      f.request.mock.calls.filter(
        (call) => call[0] === "computer.settings.snapshot",
      ),
    ).toHaveLength(1);
  });
});

it("selects an immutable acknowledged mutation publication without transport or renewal", async () => {
  const f = await fixture();
  expect(() => f.bridge.settingsMutationPublication(1)).toThrow(
    "computer_publication_unavailable",
  );
  f.serve();
  const publication = f.bridge.settingsMutationPublication(1);
  expect(publication.generation).toBe("1");
  Object.assign(publication, { fence: "999" });
  expect(f.bridge.settingsMutationPublication(1).fence).toBe("1");
  expect(() => f.bridge.settingsMutationPublication(2)).toThrow(
    "computer_publication_unavailable",
  );
  expect(f.request).not.toHaveBeenCalled();
  f.serve("none");
  expect(() => f.bridge.settingsMutationPublication(1)).toThrow(
    "computer_publication_unavailable",
  );
  expect(f.bridge.settingsReadState(1)).toBe("inactive");
});
