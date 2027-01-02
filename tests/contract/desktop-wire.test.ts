import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { execFileSync, spawn } from "node:child_process";
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { join, resolve } from "node:path";
import { performance } from "node:perf_hooks";
import { Client } from "../../apps/desktop/engine/bridge/client.ts";
import { BridgeError } from "../../apps/desktop/engine/bridge/errors.ts";
import { spawnCore } from "../../apps/desktop/engine/bridge/process/spawn.ts";
import { unstatedProfile } from "../../apps/desktop/engine/bridge/channel/handshake.ts";
import {
  nativeArguments,
  type NativeCoreLaunch,
} from "../../apps/desktop/engine/bridge/process/launch.ts";
import {
  Decoder,
  frame,
  parseJSON,
} from "../../apps/desktop/engine/bridge/channel/frame.ts";
import { SettingsDocuments } from "../../apps/desktop/engine/bridge/computer/settings.ts";
import { TaskModelPolicyBridge } from "../../apps/desktop/engine/bridge/task/policy.ts";
import { resolveOwnerTaskModel } from "../fixtures/owner-task-model.ts";
import { ProductSettingsStore } from "../support/settings.ts";
import { RuledConfigurationService as ProductConfigurationService } from "../support/rules.ts";
import { taskPolicy } from "../fixtures/task-policy.ts";
import {
  validUnicode,
  knownMethod,
  requiresOperationID,
  schemaSHA256,
  validate,
  type Status,
} from "../../apps/desktop/engine/bridge/wire.ts";
import { profileParent } from "../support/settings.ts";

let directory: string;
let executable: string;
beforeAll(() => {
  directory = mkdtempSync(join(profileParent(), "farol-core-"));
  executable = join(directory, "farol");
  execFileSync(
    "go",
    [
      "build",
      "-ldflags",
      "-X github.com/legrch/farol/apps/engine/boot.BuildID=k0-test",
      "-o",
      executable,
      "./apps/engine/cmd/farol",
    ],
    { cwd: process.cwd() },
  );
}, 300_000);
afterAll(() => rmSync(directory, { recursive: true, force: true }));

// A start over a private state directory of its own, as the desktop names one.
// The engine makes its profile there and names it in its reply.
function ownState(): NativeCoreLaunch {
  return {
    stateDirectory: mkdtempSync(join(directory, "state-")),
    home: directory,
    ownerId: "owner-desktop",
  };
}

describe("K0 real inherited-pipe process", () => {
  it("selects Go Task model policy over the real pipe with legacy semantic parity", async () => {
    const client = await spawnCore(
      executable,
      unstatedProfile,
      "k0-test",
      15_000,
      ownState(),
    );
    try {
      const bridge = new TaskModelPolicyBridge(client);
      const changed = taskPolicy();
      changed.harnesses.codex!.models.simple!.model = "new-unselected-policy";
      const unsupported = {
        defaultHarness: "other",
        harnesses: { other: taskPolicy().harnesses.codex! },
      };
      const cases = [
        { config: taskPolicy(), selection: {} },
        { config: taskPolicy(), selection: { model: "simple" } },
        { config: taskPolicy(), selection: { model: "sol", effort: "max" } },
        { config: changed, selection: {} },
        { config: undefined, selection: {} },
        { config: null, selection: {} },
        { config: {}, selection: {} },
        { config: unsupported, selection: {} },
        { config: taskPolicy(), selection: { harness: "missing" } },
        { config: taskPolicy(), selection: { model: "missing" } },
      ];
      for (const test of cases) {
        const expected = resolveOwnerTaskModel(
          { tasks: test.config },
          test.selection,
        );
        const actual = await bridge.resolve(9, test.config, test.selection);
        expect(actual).toEqual(
          expected.status === "ready"
            ? {
                status: "ready",
                selection: expected.selection,
                configSha256: expected.configSha256,
              }
            : expected,
        );
      }
      const store = new ProductSettingsStore({
        root: join(directory, "task-model-settings"),
      });
      const resolve = vi.fn((revision, config, selection) =>
        bridge.resolve(revision, config, selection),
      );
      const owner = new ProductConfigurationService(store, {
        taskModelPolicy: resolve,
      });
      await owner.initialize();
      const initial = owner.snapshot();
      if (initial.status !== "ready")
        throw new Error("settings fixture unavailable");
      await owner.seed({
        ...initial.settings,
        revision: initial.settings.revision + 1,
        tasks: taskPolicy(),
      });
      await expect(
        owner.resolveTaskModel({ harness: "codex" }),
      ).resolves.toMatchObject({
        status: "ready",
        selection: { model: "gpt-6-luna", effort: "medium" },
      });
      expect(resolve).toHaveBeenCalledOnce();
      expect((await client.request("task.handoff.catalogue", {})).status).toBe(
        "unavailable",
      );
    } finally {
      await client.closeAndObserve();
    }
  });
  it("returns a measured exact process identity and refuses a read that names nothing", async () => {
    const started = performance.now();
    let client: Client | undefined;
    let phase = "spawn-and-handshake";
    try {
      // This first request includes a cold native process start, matching the
      // desktop's bounded startup budget. Later RPCs keep their ordinary
      // two-second deadlines. A timeout still owns cleanup of this one child.
      const hello = vi.spyOn(Client.prototype, "handshake");
      client = await spawnCore(
        executable,
        unstatedProfile,
        "k0-test",
        15_000,
        ownState(),
      );
      const identity = await hello.mock.results[0]!.value;
      hello.mockRestore();
      phase = "status";
      const result = await client.request(
        "core.status",
        {},
        { id: "status-1" },
      );
      expect(result.status).toBe("ok");
      expect(result.requestId).toBe("status-1");
      expect(validate("Status", result.data)).toBe(true);
      const status = result.data as unknown as Status;
      expect(BigInt(status.pid)).toBeGreaterThan(0n);
      expect(BigInt(status.uptimeNanoseconds)).toBeGreaterThan(0n);
      expect(status.buildId).toBe("k0-test");
      expect(status.backendGeneration).toBe(result.context.backendGeneration);
      console.info(
        JSON.stringify({
          evidence: "K0 process/status",
          pid: status.pid,
          buildId: status.buildId,
          profileId: status.profileId,
          backendGeneration: status.backendGeneration,
          roundTripMs: performance.now() - started,
          schemaSHA256,
        }),
      );
      phase = "capability-checks";
      const capabilities = identity.capabilities;
      expect(capabilities).toContain("core.status");
      expect(Object.isFrozen(capabilities)).toBe(true);
      expect(() =>
        (capabilities as string[]).push("computer.settings.document.publish"),
      ).toThrow();
      expect(await client.request("computer.workspace.read", {})).toMatchObject(
        { status: "refused", code: "invalid_read_request" },
      );
      // A settled caller ID is not a lifetime fence: the call gets the next
      // wire sequence, and the reply maps back to the caller's ID.
      expect(
        await client.request("core.status", {}, { id: "status-1" }),
      ).toMatchObject({ status: "ok", requestId: "status-1" });
    } catch (error) {
      // Content-free phase evidence; preserve the original error and budgets.
      console.info(
        JSON.stringify({
          evidence: "K0 process/status failure",
          phase,
          elapsedMs: performance.now() - started,
          failure:
            error instanceof BridgeError && error.code === "response_timeout"
              ? "response_timeout"
              : "other_failure",
          cleanup: client?.cleanupState ?? "spawnCore-owned",
        }),
      );
      throw error;
    } finally {
      await client?.close();
    }
    expect(await client!.closeAndObserve()).toEqual({
      exitCode: 0,
      signal: null,
      forced: false,
    });
    expect(() => client!.verifiedContext).toThrow("backend_unavailable");
  });
  it("refuses wrong build/profile/version and missing backend", async () => {
    await expect(
      spawnCore(executable, unstatedProfile, "wrong-build", 15_000, ownState()),
    ).rejects.toMatchObject({ state: "refused" });
    await expect(
      spawnCore(
        join(directory, "missing"),
        "test",
        "k0-test",
        15_000,
        ownState(),
      ),
    ).rejects.toMatchObject({ state: "unavailable" });
    const child = spawn(executable, ["serve", ...nativeArguments(ownState())]);
    const client = new Client(child, true);
    try {
      expect(() => client.verifiedContext).toThrow("handshake_required");
      await expect(
        client.handshake(
          {
            // Protocol 1.0 (unsequenced requests) is a different major.
            protocolMajor: 1,
            protocolMinor: 0,
            buildId: "k0-test",
            profileId: unstatedProfile,
          },
          1000,
        ),
      ).rejects.toMatchObject({
        state: "refused",
        code: "handshake_refused",
      });
    } finally {
      await client.close();
    }
  });
  it("carries a stale context refusal from the real backend, which writes no diagnostics", async () => {
    const child = spawn(executable, ["serve", ...nativeArguments(ownState())]);
    let diagnostics = "";
    child.stderr.on("data", (chunk: Buffer) => {
      diagnostics += chunk.toString();
    });
    const closed = new Promise<void>((resolve) =>
      child.once("close", () => resolve()),
    );
    const decoder = new Decoder();
    const responses: unknown[] = [];
    const answered = new Promise<unknown>((resolve, reject) => {
      child.once("error", reject);
      child.once("close", () =>
        reject(new Error(`ended without an answer: ${diagnostics}`)),
      );
      child.stdout.on("data", (chunk: Buffer) => {
        try {
          decoder.push(chunk, (v) => {
            responses.push(v);
            resolve(v);
          });
        } catch (error) {
          reject(error);
        }
      });
    });
    // No answer and no end: the engine is stopped, which rejects above.
    const limit = setTimeout(() => child.kill("SIGKILL"), 15_000);
    const wireId = (sequence: number) =>
      `desktop-call:e0000000-0000-4000-8000-000000000001:${sequence}`;
    try {
      child.stdin.write(
        frame({
          jsonrpc: "2.0",
          id: wireId(1),
          method: "core.handshake",
          params: {
            body: {
              protocolMajor: 2,
              protocolMinor: 0,
              buildId: "k0-test",
              profileId: unstatedProfile,
            },
          },
        }),
      );
      // The engine names its profile in the reply.
      const named = await answered;
      expect(named).toMatchObject({
        id: wireId(1),
        result: { context: { profileId: expect.any(String) } },
      });
      const { profileId } = (
        named as { result: { context: { profileId: string } } }
      ).result.context;
      child.stdin.write(
        frame({
          jsonrpc: "2.0",
          id: wireId(2),
          method: "core.status",
          params: {
            context: { profileId, backendGeneration: "old" },
            body: {},
          },
        }),
      );
    } finally {
      child.stdin.end();
      await closed;
      clearTimeout(limit);
    }
    expect(responses[1]).toMatchObject({
      id: wireId(2),
      error: { code: -32002 },
    });
    expect(diagnostics).toBe("");
  });
});

async function fixture(
  script: string,
): Promise<{ client: Client; child: ReturnType<typeof spawn> }> {
  const target = join(directory, `fixture-${Math.random()}.mjs`);
  writeFileSync(target, script);
  const child = spawn(process.execPath, [target]);
  const client = new Client(child, true);
  return { client, child };
}

it("preserves the document wait after a native pipe reply waits through an event-loop stall", async () => {
  // Real child/stdout and blocked Node event loop; the peer's Go-style reply
  // is controlled. This is not Electron dialog or live Go acceptance.
  const { client, child } = await fixture(`
const context={profileId:'test',backendGeneration:'verified'};
function answer(req,result){const body=Buffer.from(JSON.stringify({jsonrpc:'2.0',id:req.id,result:{requestId:req.id,context,...result}}));const h=Buffer.alloc(4);h.writeUInt32BE(body.length);process.stdout.write(Buffer.concat([h,body]));}
function send(req,data){answer(req,{status:'ok',data});}
let input=Buffer.alloc(0),polls=0,held;
process.stdin.on('data',chunk=>{input=Buffer.concat([input,chunk]);while(input.length>=4){const n=input.readUInt32BE();if(input.length<4+n)return;const req=JSON.parse(input.subarray(4,4+n));input=input.subarray(4+n);
if(req.method==='core.handshake')send(req,{protocolMajor:1,protocolMinor:0,buildId:'k0-test',profileId:'test',backendGeneration:'verified',capabilities:[],maxFrameBytes:1048576});
else if(req.method==='computer.settings.document.next'){if(++polls===1)send(req,{sequence:'1',served:'none'});else {held=req;process.stderr.write('second-poll-held\\n');}}
else if(req.method==='core.status'){if(held){answer(held,{status:'unavailable',code:'settings_document_quiet'});held=undefined;}send(req,{polls});}
}});
`);
  let secondPollHeld = false;
  let diagnostic = "";
  const observePoll = (chunk: Buffer) => {
    diagnostic += chunk.toString();
    secondPollHeld = diagnostic.includes("second-poll-held\n");
  };
  child.stderr?.on("data", observePoll);
  const shown: string[] = [];
  const documents = new SettingsDocuments(client, (state) =>
    shown.push(state.sequence),
  );
  try {
    await client.handshake(
      {
        protocolMajor: 1,
        protocolMinor: 0,
        buildId: "k0-test",
        profileId: "test",
      },
      1000,
    );
    documents.follow(() => {});
    Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 16000);
    // Wait for the actual original peer to receive the second poll. A fixed
    // 20 ms delay also raced the parent's pending pipe IO under host load.
    await vi.waitFor(() => expect(secondPollHeld).toBe(true), {
      timeout: 3000,
      interval: 10,
    });
    expect(documents.state).toBe("running");
    expect(shown).toEqual(["1"]);
    const stopped = documents.stop();
    const status = await client.request("core.status", {});
    expect(status.data).toEqual({ polls: 2 });
    await stopped;
    expect(documents.state).toBe("stopped");
  } finally {
    child.stderr?.off("data", observePoll);
    await client.close();
    await documents.stop();
  }
}, 25000);

it("never accepts a crossed response ID or retries a lost response", async () => {
  for (const mode of ["crossed", "lost"]) {
    const { client } = await fixture(
      `process.stdin.on('data',()=>{${mode === "crossed" ? `const body=Buffer.from(JSON.stringify({jsonrpc:'2.0',id:'other',error:{code:-32600,message:'wrong'}}));const h=Buffer.alloc(4);h.writeUInt32BE(body.length);process.stdout.write(Buffer.concat([h,body]));` : ""}});`,
    );
    try {
      await expect(
        client.handshake(
          {
            protocolMajor: 1,
            protocolMinor: 0,
            buildId: "k0-test",
            profileId: "test",
          },
          mode === "crossed" ? 2000 : 100,
        ),
      ).rejects.toMatchObject({
        state: "unknown",
        code: mode === "crossed" ? "crossed_response_id" : "response_timeout",
      });
    } finally {
      await client.close();
    }
  }
});
it("pins reproducible generation", () => {
  execFileSync(process.execPath, [
    resolve("tooling/generate-desktop-wire.mjs"),
    "--check",
  ]);
});

it("binds event gaps to the verified incarnation and bounds stream memory", async () => {
  for (const mode of ["gap", "stale", "streams"]) {
    const script = `
const context={profileId:'test',backendGeneration:'verified'};
function send(value){const body=Buffer.from(JSON.stringify(value));const h=Buffer.alloc(4);h.writeUInt32BE(body.length);process.stdout.write(Buffer.concat([h,body]));}
let input=Buffer.alloc(0);
process.stdin.on('data',chunk=>{input=Buffer.concat([input,chunk]);while(input.length>=4){const n=input.readUInt32BE();if(input.length<4+n)return;const req=JSON.parse(input.subarray(4,4+n));input=input.subarray(4+n);if(req.method==='core.handshake'){send({jsonrpc:'2.0',id:req.id,result:{status:'ok',requestId:req.id,context,data:{protocolMajor:1,protocolMinor:0,buildId:'k0-test',profileId:'test',backendGeneration:'verified',capabilities:['core.status'],maxFrameBytes:1048576}}});}else{
for(let i=0;i<${mode === "streams" ? "65" : mode === "gap" ? "3" : "1"};i++){send({jsonrpc:'2.0',method:'core.event',params:{context:${mode === "stale" ? "{...context,backendGeneration:'old'}" : "context"},stream:${mode === "streams" ? "'stream-'+i" : "'status'"},sequence:${mode === "gap" ? "String(i===0?1:i+2)" : "'1'"},kind:'changed',data:{}}});}
send({jsonrpc:'2.0',id:req.id,result:{status:'ok',requestId:req.id,context,data:{}}});
}}});`;
    const { client } = await fixture(script);
    try {
      await client.handshake(
        {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "k0-test",
          profileId: "test",
        },
        1000,
      );
      const seen: boolean[] = [];
      const dispose = client.subscribe((_event, stale) => seen.push(stale));
      if (mode === "gap") {
        await client.request("core.status", {});
        expect(seen).toEqual([false, true, true]);
      } else {
        await expect(client.request("core.status", {})).rejects.toMatchObject({
          state: "unknown",
          code:
            mode === "stale" ? "stale_event_context" : "event_stream_budget",
        });
      }
      dispose();
    } finally {
      await client.close();
    }
  }
});

it("cleans up its exact owned child after fatal timeout without an explicit close", async () => {
  const { client, child } = await fixture(
    "process.stdin.resume();setInterval(()=>{},1000);",
  );
  const terminal = new Promise<void>((resolve) =>
    child.once("close", () => resolve()),
  );
  await expect(
    client.handshake(
      {
        protocolMajor: 1,
        protocolMinor: 0,
        buildId: "k0-test",
        profileId: "test",
      },
      200,
    ),
  ).rejects.toMatchObject({ state: "unknown", code: "response_timeout" });
  await terminal;
  expect(client.cleanupState).toBe("confirmed");
  expect(child.signalCode).toBe("SIGKILL");
  expect(await client.closeAndObserve()).toEqual({
    exitCode: null,
    signal: "SIGKILL",
    forced: true,
  });
  await expect(client.request("core.status", {})).rejects.toMatchObject({
    state: "unavailable",
  });
  // The child ignores the end of its input for the five seconds it is given.
}, 15000);

it("isolates a throwing observer from a response in the same frame buffer", async () => {
  const { client, child } = await fixture(`
const context={profileId:'test',backendGeneration:'verified'};
function encode(value){const body=Buffer.from(JSON.stringify(value));const h=Buffer.alloc(4);h.writeUInt32BE(body.length);return Buffer.concat([h,body]);}
let input=Buffer.alloc(0),sequence=0;
process.stdin.on('data',chunk=>{input=Buffer.concat([input,chunk]);while(input.length>=4){const n=input.readUInt32BE();if(input.length<4+n)return;const req=JSON.parse(input.subarray(4,4+n));input=input.subarray(4+n);const response={jsonrpc:'2.0',id:req.id,result:{status:'ok',requestId:req.id,context,data:req.method==='core.handshake'?{protocolMajor:1,protocolMinor:0,buildId:'k0-test',profileId:'test',backendGeneration:'verified',capabilities:['core.status'],maxFrameBytes:1048576}:{}}};
const frames=req.method==='core.handshake'?[encode(response)]:[encode({jsonrpc:'2.0',method:'core.event',params:{context,stream:'status',sequence:String(++sequence),kind:'changed',data:{}}}),encode(response)];process.stdout.write(Buffer.concat(frames));
}});`);
  try {
    await client.handshake(
      {
        protocolMajor: 1,
        protocolMinor: 0,
        buildId: "k0-test",
        profileId: "test",
      },
      2000,
    );
    let failedCalls = 0;
    const sequences: string[] = [];
    client.subscribe(() => {
      failedCalls++;
      throw new Error("local observer failure");
    });
    client.subscribe((event) => sequences.push(event.sequence));
    for (const id of ["observer-response-1", "observer-response-2"]) {
      await expect(
        client.request("core.status", {}, { id }),
      ).resolves.toMatchObject({ status: "ok", requestId: id });
    }
    expect(failedCalls).toBe(1);
    expect(sequences).toEqual(["1", "2"]);
    expect(client.cleanupState).toBe("none");
    expect(child.exitCode).toBeNull();
    expect(child.signalCode).toBeNull();
  } finally {
    await client.close();
  }
});

it("validates decoded binary64 integer values consistently across number spellings", () => {
  for (const number of [
    "1",
    "1.0",
    "1e0",
    "10e-1",
    "1.00000000000000001",
    "0.99999999999999999",
  ]) {
    expect(
      validate(
        "Handshake",
        parseJSON(
          `{"protocolMajor":${number},"protocolMinor":0.0,"buildId":"build","profileId":"test"}`,
        ),
      ),
    ).toBe(true);
  }
  for (const number of ["1.5", "-1", "4294967296", "1e1000"]) {
    expect(
      validate(
        "Handshake",
        parseJSON(
          `{"protocolMajor":${number},"protocolMinor":0,"buildId":"build","profileId":"test"}`,
        ),
      ),
    ).toBe(false);
  }
  for (const number of ["-32600", "-32600.0", "-3.26e4"]) {
    expect(
      validate(
        "Fault",
        parseJSON(`{"code":${number},"message":"invalid request"}`),
      ),
    ).toBe(true);
  }
});

it("keeps authoritative snapshots unsupported until their owner contract exists", () => {
  expect(
    validate("Event", {
      jsonrpc: "2.0",
      method: "core.event",
      params: {
        context: { profileId: "test", backendGeneration: "verified" },
        stream: "status",
        sequence: "1",
        kind: "snapshot",
        data: {},
      },
    }),
  ).toBe(false);
});

function terminalFixture(
  mode: "coalesced" | "coalesced-invalid" | "eof",
): string {
  return `
const context={profileId:'test',backendGeneration:'verified'};
function encode(value){const body=Buffer.from(JSON.stringify(value));const h=Buffer.alloc(4);h.writeUInt32BE(body.length);return Buffer.concat([h,body]);}
let input=Buffer.alloc(0);
process.stdin.on('data',chunk=>{input=Buffer.concat([input,chunk]);while(input.length>=4){const n=input.readUInt32BE();if(input.length<4+n)return;const req=JSON.parse(input.subarray(4,4+n));input=input.subarray(4+n);
if(req.method==='core.handshake'){
 const hello=encode({jsonrpc:'2.0',id:req.id,result:{status:'ok',requestId:req.id,context,data:{protocolMajor:1,protocolMinor:0,buildId:'k0-test',profileId:'test',backendGeneration:'verified',capabilities:['core.status'],maxFrameBytes:1048576}}});
 const event=encode({jsonrpc:'2.0',method:'core.event',params:{context:${mode === "coalesced-invalid" ? "{...context,backendGeneration:'stale'}" : "context"},stream:'status',sequence:'1',kind:'changed',data:{}}});
 process.stdout.write(${mode.startsWith("coalesced") ? "Buffer.concat([hello,event])" : "hello"});
}else{${mode === "eof" ? "process.stdout.end();" : "process.stdout.write(encode({jsonrpc:'2.0',id:req.id,result:{status:'ok',requestId:req.id,context,data:{}}}));"}}
}});
${mode === "eof" ? "setInterval(()=>{},1000);" : "process.stdin.on('end',()=>process.exit(0));"}
`;
}
it("adopts a verified handshake before a coalesced valid event", async () => {
  const { client } = await fixture(terminalFixture("coalesced"));
  const seen: string[] = [];
  client.subscribe((event) => seen.push(event.sequence));
  try {
    await client.handshake(
      {
        protocolMajor: 1,
        protocolMinor: 0,
        buildId: "k0-test",
        profileId: "test",
      },
      2000,
    );
    expect(seen).toEqual(["1"]);
    await expect(
      client.request("core.status", {}, { id: "after-handshake-event" }),
    ).resolves.toMatchObject({
      status: "ok",
      requestId: "after-handshake-event",
    });
  } finally {
    await client.close();
  }
});
it("closes admission and settles dispatched work on clean stdout EOF", async () => {
  const { client, child } = await fixture(terminalFixture("eof"));
  let settled: unknown;
  let pending: Promise<void> | undefined;
  try {
    await client.handshake(
      {
        protocolMajor: 1,
        protocolMinor: 0,
        buildId: "k0-test",
        profileId: "test",
      },
      2000,
    );
    const ended = new Promise<void>((resolve) =>
      child.stdout!.once("end", resolve),
    );
    pending = client
      .request("core.status", {}, { id: "lost-at-eof", timeoutMs: 30000 })
      .then(
        () => {
          settled = { state: "ok" };
        },
        (error) => {
          settled = error;
        },
      );
    await ended;
    await Promise.resolve();
    expect(settled).toMatchObject({
      state: "unknown",
      code: "transport_ended",
    });
    await expect(
      client.request("core.status", {}, { id: "after-eof" }),
    ).rejects.toMatchObject({
      state: "unavailable",
      code: "backend_unavailable",
    });
  } finally {
    await client.close();
    await pending;
  }
  expect(client.cleanupState).toBe("confirmed");
});
it("uses the same bounded UTC timestamp grammar as Go", () => {
  for (const value of [
    "0001-01-01T00:00:00Z",
    "2024-02-29T12:00:00Z",
    "2026-10-02T12:00:00.1Z",
    "2026-10-02T12:00:00.123456789Z",
  ])
    expect(validate("utc", value), value).toBe(true);
  for (const value of [
    "0000-01-01T00:00:00Z",
    "2023-02-29T12:00:00Z",
    "2026-10-02T12:00:00.1234567890Z",
    "2026-10-02T12:00:00,1Z",
    "2026-10-02T12:00:00.Z",
    "2026-10-02T12:00:00+00:00",
    "2026-10-02T12:00:00Z\n",
  ])
    expect(validate("utc", value), value).toBe(false);
});

it("does not return a connected client after a coalesced invalid event", async () => {
  const { client } = await fixture(terminalFixture("coalesced-invalid"));
  try {
    await expect(
      client.handshake(
        {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "k0-test",
          profileId: "test",
        },
        2000,
      ),
    ).rejects.toMatchObject({ state: "unknown", code: "backend_unavailable" });
    await expect(client.request("core.status", {})).rejects.toMatchObject({
      state: "unavailable",
      code: "backend_unavailable",
    });
  } finally {
    await client.close();
  }
  expect(client.cleanupState).toBe("confirmed");
});

it("generates one immutable method effect authority for both peers", () => {
  for (const method of ["task.handoff.create", "chat.conversation.observe"]) {
    expect(knownMethod(method)).toBe(true);
    expect(requiresOperationID(method)).toBe(true);
  }
  for (const method of [
    "core.handshake",
    "core.status",
    "computer.workspace.read",
    "task.handoff.status",
  ]) {
    expect(knownMethod(method)).toBe(true);
    expect(requiresOperationID(method)).toBe(false);
  }
  expect(knownMethod("unknown.eval")).toBe(false);
});

it("rejects missing or unknown method kinds before generating peers", () => {
  const root = join(directory, "invalid-method-schema");
  mkdirSync(join(root, "tooling"), { recursive: true });
  mkdirSync(join(root, "api/desktop/v1"), { recursive: true });
  writeFileSync(
    join(root, "tooling/generate-desktop-wire.mjs"),
    readFileSync(resolve("tooling/generate-desktop-wire.mjs")),
  );
  writeFileSync(
    join(root, "api/desktop/v1/schema.json"),
    JSON.stringify({
      generator: "farol-wire/1",
      methods: { "task.create": "effect" },
    }),
  );
  expect(() =>
    execFileSync(
      process.execPath,
      [join(root, "tooling/generate-desktop-wire.mjs")],
      { stdio: "pipe" },
    ),
  ).toThrow("unsupported generator");
  for (const spec of [
    undefined,
    "unknown",
    { owner: "task", kind: "effect" },
  ]) {
    writeFileSync(
      join(root, "api/desktop/v1/schema.json"),
      JSON.stringify({
        generator: "farol-wire/2",
        methods: { "task.create": spec },
      }),
    );
    expect(() =>
      execFileSync(
        process.execPath,
        [join(root, "tooling/generate-desktop-wire.mjs")],
        { stdio: "pipe" },
      ),
    ).toThrow("invalid method classification");
  }
  // Only a known effect, named once, may be relied on to be answered in order.
  for (const ordered of [
    undefined,
    ["task.list"],
    ["task.unknown"],
    ["task.create", "task.create"],
  ]) {
    writeFileSync(
      join(root, "api/desktop/v1/schema.json"),
      JSON.stringify({
        generator: "farol-wire/2",
        methods: { "task.create": "effect", "task.list": "read" },
        ordered,
      }),
    );
    expect(() =>
      execFileSync(
        process.execPath,
        [join(root, "tooling/generate-desktop-wire.mjs")],
        { stdio: "pipe" },
      ),
    ).toThrow("invalid ordered methods");
  }
});

it("admits UTF-16 pairs as scalars and refuses isolated units", () => {
  for (const value of ["🌊", "A🌊éZ", String.fromCharCode(0xd83c, 0xdf0a)])
    expect(validUnicode(value)).toBe(true);
  for (const value of [
    String.fromCharCode(0xd800),
    String.fromCharCode(0xdc00),
    String.fromCharCode(0xd800, 65),
    String.fromCharCode(0xd800, 0xd800),
  ])
    expect(validUnicode(value)).toBe(false);
});

it("detaches closed borrowed wrappers while the owner keeps its child alive", async () => {
  const child = spawn(process.execPath, [
    "-e",
    "process.stdin.on('data',data=>process.stdout.write(data));",
  ]);
  await new Promise<void>((resolve, reject) => {
    child.once("spawn", resolve);
    child.once("error", reject);
  });
  const received: Buffer[] = [];
  const ownerData = (data: Buffer): void => {
    received.push(data);
  };
  child.stdout.on("data", ownerData);
  const watch = [
    [child.stdout, "data"],
    [child.stdout, "end"],
    [child.stdout, "error"],
    [child.stdin, "error"],
    [child.stdin, "drain"],
    [child.stderr, "data"],
    [child, "error"],
    [child, "close"],
  ] as const;
  const baseline = watch.map(([source, event]) => source.listenerCount(event));
  try {
    for (let index = 0; index < 4; index++) {
      const client = new Client(child);
      const write = vi.spyOn(child.stdin, "write").mockReturnValue(false);
      const pending = expect(
        client.handshake(
          {
            protocolMajor: 1,
            protocolMinor: 0,
            buildId: "k0-test",
            profileId: "test",
          },
          2000,
        ),
      ).rejects.toMatchObject({ state: "unknown", code: "client_closed" });
      await client.close();
      await pending;
      write.mockRestore();
      expect(
        watch.map(([source, event]) => source.listenerCount(event)),
      ).toEqual(baseline);
      child.stderr.emit("data", Buffer.from("later diagnostic"));
      expect(client.cleanupState).toBe("none");
      expect(child.exitCode).toBeNull();
      expect(child.signalCode).toBeNull();
      expect(child.stdin.destroyed).toBe(false);
      expect(child.stdout.destroyed).toBe(false);
    }
    const echo = new Promise<void>((resolve) =>
      child.stdout.once("data", () => resolve()),
    );
    child.stdin.write("owner still connected");
    await echo;
    expect(Buffer.concat(received).toString()).toBe("owner still connected");
  } finally {
    vi.restoreAllMocks();
    const terminal = new Promise<void>((resolve) =>
      child.once("close", () => resolve()),
    );
    child.kill("SIGKILL");
    await terminal;
  }
});

it("refuses independently varied fixed wire limits before generating either peer", () => {
  const root = join(directory, "unsupported-limit-schema");
  mkdirSync(join(root, "tooling"), { recursive: true });
  mkdirSync(join(root, "api/desktop/v1"), { recursive: true });
  writeFileSync(
    join(root, "tooling/generate-desktop-wire.mjs"),
    readFileSync(resolve("tooling/generate-desktop-wire.mjs")),
  );
  const schema = JSON.parse(
    readFileSync(resolve("api/desktop/v1/schema.json"), "utf8"),
  ) as Record<string, unknown>;
  for (const [name, value] of [
    ["maxFrameBytes", 524288],
    ["maxFrameBytes", "1048576"],
    ["maxFrameBytes", undefined],
    ["maxDepth", 16],
    ["maxDepth", 64],
    ["maxDepth", undefined],
    ["maxConsecutiveInvalidRequests", 4096],
    ["maxConsecutiveInvalidRequests", "64"],
    ["maxConsecutiveInvalidRequests", undefined],
    // The protocol 1.0 lifetime request cap cannot return as metadata.
    ["maxRequests", 4096],
    ["protocolMajor", 1],
  ] as const) {
    writeFileSync(
      join(root, "api/desktop/v1/schema.json"),
      JSON.stringify({ ...schema, [name]: value }),
    );
    expect(() =>
      execFileSync(
        process.execPath,
        [join(root, "tooling/generate-desktop-wire.mjs")],
        { stdio: "pipe" },
      ),
    ).toThrow("unsupported wire limits");
  }
});

describe("recovery archive observations", () => {
  const stored = JSON.parse(
    readFileSync(
      new URL("../fixtures/desktop/chat-archive.json", import.meta.url),
      "utf8",
    ),
  );
  it("keeps stored data separate from accepted history and effect methods", () => {
    expect(validate("ChatArchiveReply", stored)).toBe(true);
    expect(validate("ChatHistoryResult", stored)).toBe(false);
    for (const method of ["chat.retired.list", "chat.retired.read"]) {
      expect(knownMethod(method)).toBe(true);
      expect(requiresOperationID(method)).toBe(false);
    }
    expect(validate("ChatArchiveListRequest", { after: "" })).toBe(true);
    expect(
      validate("ChatArchiveReadRequest", {
        key: stored.summary.key,
        digest: stored.summary.digest,
      }),
    ).toBe(true);
  });
  it("refuses promoted provenance, authority fields and oversized observations", () => {
    for (const change of [
      { observation: "completed" },
      { acknowledged: true },
      { complete: true },
      { ownerId: "other" },
      { summary: { ...stored.summary, recordedOutcome: "accepted" } },
      { summary: { ...stored.summary, digest: "B".repeat(64) } },
      { summary: { ...stored.summary, bytes: 8193 } },
      { text: "x".repeat(8193) },
    ])
      expect(validate("ChatArchiveReply", { ...stored, ...change })).toBe(
        false,
      );
    expect(
      validate("ChatArchiveListRequest", { after: "", profileId: "other" }),
    ).toBe(false);
    expect(
      validate("ChatArchivePage", {
        observation: "stored_unconfirmed",
        entries: Array.from({ length: 33 }, () => stored.summary),
        next: stored.summary.key,
        unresolved: true,
      }),
    ).toBe(false);
  });
});

it("keeps numeric polling observations read-only and rejects authority/URL fields", () => {
  const binding = {
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "1",
  };
  const request = {
    binding,
    samples: { cycles: "10", errors: "2", lastSuccessMillis: "1700000000000" },
  };
  expect(knownMethod("computer.connector.polling")).toBe(true);
  expect(requiresOperationID("computer.connector.polling")).toBe(false);
  expect(validate("ComputerConnectorPollingRequest", request)).toBe(true);
  for (const samples of [
    { ...request.samples, url: "http://example.com" },
    { ...request.samples, attachment: true },
    { cycles: 10 },
    { cycles: "01" },
  ])
    expect(
      validate("ComputerConnectorPollingRequest", { binding, samples }),
    ).toBe(false);
  for (const state of ["recent", "stale", "no_success", "unknown"])
    expect(
      validate("ComputerConnectorPollingState", {
        binding,
        state,
        observedAtMillis: "1700000000000",
      }),
    ).toBe(true);
  expect(
    validate("ComputerConnectorPollingState", {
      binding,
      state: "attached",
      observedAtMillis: "1700000000000",
    }),
  ).toBe(false);
});
