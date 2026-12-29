import { describe, expect, it, vi } from "vitest";
import { GoComputerAuthority } from "./authority";
import type { Client } from "../bridge/client";
import type { LedgerAnswer } from "../bridge/chat/operation";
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
      if (method === "computer.settings.list")
        data = {
          publication: input.publication!,
          workspaceId: input.workspaceId!,
          relativePath: input.relativePath!,
          root: { path: "/synthetic/work", device: "1", inode: "2" },
          entries: ["note.md", "folder/"],
          truncated: false,
        };
      else throw new Error(`Unexpected RPC: ${method}`);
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
  // Go's one admission under the publication lent to it.
  const admit = vi.fn<
    (publication: ComputerAuthorityPublication) => Promise<LedgerAnswer<string>>
  >(async () => ({ status: "done", value: "admitted" }));
  return { bridge, request, serve, admit };
}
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
    await f.bridge.spend(f.admit);
    await f.bridge.listSettings(generation, workspaces[0]!.workspaceId, ".");
    expect(f.admit).toHaveBeenCalledTimes(1);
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
    await expect(f.bridge.spend(f.admit)).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(f.admit).not.toHaveBeenCalled();
  });

  it("lends each publication Go serves to one admission", async () => {
    const f = await fixture();
    const publication = f.serve();
    await expect(f.bridge.spend(f.admit)).resolves.toEqual({
      status: "done",
      value: "admitted",
    });
    expect(f.admit).toHaveBeenCalledExactlyOnceWith(publication);
    // The same publication named again by a later state restores nothing.
    f.serve("granted", publication);
    await expect(f.bridge.spend(f.admit)).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(f.admit).toHaveBeenCalledTimes(1);
    const next = f.serve();
    await f.bridge.spend(f.admit);
    expect(f.admit).toHaveBeenLastCalledWith(next);
  });

  // A slow wait reads only the state after a withdrawal and the publication
  // that followed it, so "none" is never seen: another fence says it.
  it("takes another fence as a withdrawal of the publication it held", async () => {
    const f = await fixture();
    const held = f.serve();
    await f.bridge.spend(f.admit);
    f.serve("granted", { ...held, fence: "3" });
    await expect(f.bridge.spend(f.admit)).resolves.toMatchObject({
      status: "done",
    });
    expect(f.admit).toHaveBeenCalledTimes(2);

    const implementation = f.request.getMockImplementation()!;
    f.request.mockImplementation(async (method, body, options) => {
      const result = await implementation(method, body, options);
      f.serve("granted", { ...held, fence: "5" });
      return result;
    });
    const { generation, workspaces } = computer;
    await expect(
      f.bridge.listSettings(generation, workspaces[0]!.workspaceId, "."),
    ).rejects.toMatchObject({ code: "settings_workspace_withdrawn" });
  });

  // A refusal admitted nothing: only that admission ends.
  it.each(["before", "during"] as const)(
    "admits under a newer publication served %s a refused admission",
    async (served) => {
      const f = await fixture();
      const publication = f.serve();
      const refused = { status: "refused", code: "AUTHORITY_EXPIRED" } as const;
      f.admit.mockImplementationOnce(async () => {
        if (served === "during") f.serve();
        return refused;
      });
      await expect(f.bridge.spend(f.admit)).resolves.toEqual(refused);
      if (served === "before") {
        // The refused publication is spent, also when a later state names it.
        f.serve("granted", publication);
        await expect(f.bridge.spend(f.admit)).rejects.toMatchObject({
          code: "computer_publication_unavailable",
        });
        expect(f.admit).toHaveBeenCalledTimes(1);
        f.serve();
      }
      await expect(f.bridge.spend(f.admit)).resolves.toMatchObject({
        status: "done",
      });
    },
  );

  it("keeps blocking after an admission that threw", async () => {
    const f = await fixture();
    f.serve();
    f.admit.mockRejectedValueOnce(new Error("lost"));
    await expect(f.bridge.spend(f.admit)).rejects.toThrow("lost");
    f.serve();
    await expect(f.bridge.spend(f.admit)).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(f.admit).toHaveBeenCalledTimes(1);
  });

  // The next admission is where Go takes back what the unknown one left.
  it("reaches Go again after an unknown admission, only under a newer publication", async () => {
    const f = await fixture();
    const publication = f.serve();
    const unknown = { status: "unknown", code: "review" } as const;
    f.admit.mockResolvedValueOnce(unknown);
    await expect(f.bridge.spend(f.admit)).resolves.toEqual(unknown);
    f.serve("granted", publication);
    await expect(f.bridge.spend(f.admit)).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(f.admit).toHaveBeenCalledTimes(1);
    f.serve();
    await expect(f.bridge.spend(f.admit)).resolves.toMatchObject({
      status: "done",
    });
    expect(f.admit).toHaveBeenCalledTimes(2);
  });

  it("lends nothing while another admission is under way", async () => {
    const f = await fixture();
    f.serve();
    await f.bridge.spend(async () => {
      f.serve();
      await expect(f.bridge.spend(f.admit)).rejects.toMatchObject({
        code: "computer_publication_unavailable",
      });
      return { status: "done", value: null };
    });
    expect(f.admit).not.toHaveBeenCalled();
  });

  it("serves an empty approval to the owner and admits no file read", async () => {
    const f = await fixture();
    f.serve("empty");
    await expect(f.bridge.spend(f.admit)).rejects.toMatchObject({
      code: "computer_publication_unavailable",
    });
    expect(
      f.bridge.settingsMutationPublication(computer.generation),
    ).toMatchObject({ generation: String(computer.generation) });
    expect(f.bridge.settingsReadState(computer.generation)).toBe("available");
    expect(f.request).not.toHaveBeenCalled();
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
