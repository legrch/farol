import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { spawnCore, type Client } from "../../apps/desktop/bridge/client.ts";
import { BridgeError } from "../../apps/desktop/bridge/errors.ts";
import { TaskRegistryBridge } from "../../apps/desktop/bridge/registry.ts";
import {
  RouteTurnBridge,
  type RouteAnswer,
  type RouteStopEvidence,
} from "../../apps/desktop/bridge/route.ts";
import type { Json } from "../../apps/desktop/bridge/wire.ts";
import type { RouteTurnOwner } from "../../apps/desktop/provider/owner.ts";
import { startRouteBRuntime } from "../../apps/desktop/runtime/route.ts";

// The desktop's turn bridge against the real Go turn service, its records, the
// real task registry and their close, over the real frames. The peer is the
// tests/fixtures/route-turn command: `farol serve` takes a state directory only
// with a macOS profile. Nothing native, no window and no installed state.

let directory: string;
let executable: string;
let states = 0;
beforeAll(() => {
  directory = realpathSync(mkdtempSync(join(tmpdir(), "farol-turns-")));
  executable = join(directory, "route-turn");
  execFileSync(
    "go",
    ["build", "-o", executable, "./tests/fixtures/route-turn"],
    { cwd: process.cwd() },
  );
}, 300_000);
afterAll(() => rmSync(directory, { recursive: true, force: true }));

const open: Client[] = [];
// A turn left in flight must not hold the service's close back.
afterEach(async () => {
  for (const client of open.splice(0)) await end(client);
});
// The server ends by itself. A poll that is out when the pipe closes cannot be
// answered, which the server reports with its exit code, as for every method it
// runs beside the reader (transport/desktop). Go may announce one more change
// while the bridge closes: that answers the last poll, and none is out.
async function end(client: Client, polled = false): Promise<void> {
  const { exitCode, ...rest } = await client.closeAndObserve();
  expect(rest).toEqual({ signal: null, forced: false });
  expect(polled ? [0, 1] : [0]).toContain(exitCode);
}

const sha256 = (value: string): string =>
  createHash("sha256").update(value).digest("hex");
const state = (): string => join(directory, `state-${++states}`);

function done<T>(answer: RouteAnswer<T>): T {
  if (answer.status !== "done")
    throw new Error(`${answer.status}: ${answer.code}`);
  return answer.value;
}

async function until(condition: () => boolean | Promise<boolean>) {
  await expect.poll(condition, { timeout: 5_000 }).toBe(true);
}

type Options = Readonly<{
  // Every turn's lifetime passes after this long.
  expiryMs?: number;
  // The folder whose files fail the saves of the live tasks.
  faults?: string;
  stop?: () => Promise<RouteStopEvidence>;
}>;

async function launch(stateDirectory: string, options: Options = {}) {
  if (options.expiryMs !== undefined) {
    process.env.ROUTE_TURN_EXPIRY_MS = String(options.expiryMs);
  }
  if (options.faults !== undefined) {
    process.env.ROUTE_TURN_FAULTS = options.faults;
  }
  let client: Client;
  try {
    client = await spawnCore(executable, "profile", "route-turn-cpu", 15_000, {
      profile: {
        beforeSpawn: () => ({
          state: "qualified",
          binding: {
            profileId: "profile",
            root: directory,
            home: directory,
            device: "1",
            inode: "1",
          },
        }),
        close: () => ({ state: "closed" }),
      },
      ownerId: "owner",
      computerId: "computer",
      storeMode: "open",
      stateDirectory,
    });
  } finally {
    delete process.env.ROUTE_TURN_EXPIRY_MS;
    delete process.env.ROUTE_TURN_FAULTS;
  }
  open.push(client);
  const registry = new TaskRegistryBridge(client);
  expect((await registry.open()).status).toBe("done");

  // The methods whose next answer is dropped after Go acted on the request.
  const lose = new Set<string>();
  const seen: string[] = [];
  let changes = 0;
  const bridge = new RouteTurnBridge(
    {
      get verifiedContext() {
        return client.verifiedContext;
      },
      request: async (method, body, request) => {
        const outcome = await client.request(method, body, request);
        if (lose.delete(method)) throw new BridgeError("unknown", "dropped");
        return outcome;
      },
    },
    {
      stop: async (thread, epoch) => {
        seen.push(`stop ${thread} ${epoch}`);
        return (await options.stop?.()) ?? "cancelled";
      },
      ended: (turn, round, code) => seen.push(`ended ${turn} ${round} ${code}`),
      tasksChanged: () => changes++,
      lost: () => seen.push("lost"),
    },
  );

  const task = async (thread: string) => {
    const read = await registry.read();
    if (read.status !== "done") throw new Error(read.code);
    return read.value.tasks.find((item) => item.taskId === thread);
  };
  const held = async (thread: string) =>
    done(await bridge.inspect(thread)).held;
  const inFlight = async (thread: string) =>
    (await task(thread))?.turnInFlight === true;
  const request = (thread: string, name: string) => ({
    thread,
    key: sha256(`${thread} ${name}`),
    binding: sha256("binding"),
    mentions: [],
  });
  const received = async (thread: string, name = "first") => {
    const answer = done(await bridge.receive(request(thread, name)));
    return { ...answer, key: sha256(`${thread} ${name}`) };
  };
  const admitted = async (thread: string, name?: string) => {
    const turn = await received(thread, name);
    done(await bridge.admit(turn.turn, sha256("intent")));
    return turn;
  };
  const started = async (thread: string) => {
    const turn = await admitted(thread);
    const { epoch } = done(await bridge.begin(turn.turn));
    done(await bridge.start(turn.turn));
    return { ...turn, epoch };
  };
  const sent = async (thread: string) => {
    const turn = await started(thread);
    const { grant, permit } = done(await bridge.grant(turn.turn, turn.epoch));
    expect(permit).toBe("granted");
    expect(
      done(await bridge.report(turn.turn, turn.epoch, grant, "pressed")),
    ).toEqual({ accepted: true });
    return turn;
  };
  const record = (key: string) =>
    join(stateDirectory, "provider-turns", `${key}.json`);
  // A request whose answer the bridge never sees.
  const raw = (method: string, body: Json) =>
    client.request(method, body, { id: randomUUID(), timeoutMs: 30_000 });

  return {
    client,
    bridge,
    lose,
    seen,
    changes: () => changes,
    task,
    held,
    inFlight,
    request,
    received,
    admitted,
    started,
    sent,
    record,
    raw,
  };
}

const completed = { state: "completed", code: null, matches: true } as const;
const unsent = {
  state: "not_submitted",
  code: "CHATGPT_BUSY",
  matches: false,
} as const;
const unknown = {
  state: "unknown",
  code: "CHATGPT_LOST",
  matches: false,
} as const;

const callDigest = sha256("call");
function replay(key: string, callId: string) {
  return {
    key,
    binding: sha256("binding"),
    unreadable: false,
    calls: [{ id: callId, digest: callDigest }],
    outputs: [{ id: callId, digest: sha256("output") }],
  };
}

describe("desktop turn bridge over the Go service", () => {
  it("carries a whole turn with a tool call and writes its task", async () => {
    const root = state();
    const go = await launch(root);
    const turn = await go.received("thread-1");
    // Nothing is on disk before the first admission.
    expect(existsSync(join(root, "provider-turns"))).toBe(false);
    done(await go.bridge.admit(turn.turn, sha256("intent")));
    expect(existsSync(go.record(turn.key))).toBe(true);
    const { epoch, admission } = done(await go.bridge.begin(turn.turn));
    expect(admission).not.toBe("");
    done(await go.bridge.start(turn.turn));
    expect(await go.inFlight("thread-1")).toBe(true);

    const { grant } = done(await go.bridge.grant(turn.turn, epoch));
    done(await go.bridge.report(turn.turn, epoch, grant, "pressed"));
    const { callId } = done(
      await go.bridge.call(turn.turn, "request-1", callDigest),
    );
    expect(callId.startsWith(`farol_call_${turn.key.slice(0, 16)}`)).toBe(true);
    done(await go.bridge.finish(turn.turn, turn.round));
    const reply = done(
      await go.bridge.output(turn.turn, replay(turn.key, callId)),
    );
    expect(reply).toMatchObject({ callId, verdict: null });
    done(await go.bridge.deliver(turn.turn, true));
    expect(done(await go.bridge.settle(turn.turn, completed))).toEqual({
      acknowledge: true,
      host: { kind: "completed" },
    });
    done(await go.bridge.finish(turn.turn, reply.round));
    expect(await go.inFlight("thread-1")).toBe(false);
    expect(await go.held("thread-1")).toBe(false);
    // The record stays: the same request is never submitted again.
    const again = await go.received("thread-1");
    expect(await go.bridge.admit(again.turn, sha256("intent"))).toEqual({
      status: "refused",
      code: "FAROL_TURN_ALREADY_SUBMITTED",
    });
  });

  it("asks the desktop for a Stop and writes what it says", async () => {
    const go = await launch(state());
    const polling = go.bridge.poll();
    const turn = await go.sent("thread-1");
    expect(done(await go.bridge.cancel("thread-1", turn.epoch))).toEqual({
      stop: "cancelled",
    });
    expect(go.seen).toContain(`stop thread-1 ${turn.epoch}`);
    expect(await go.task("thread-1")).toMatchObject({ lifecycle: "cancelled" });
    go.bridge.close();
    await end(open.pop()!, true);
    await polling;
  });

  it("ends the pending call of a lost host", async () => {
    const go = await launch(state());
    const turn = await go.sent("thread-1");
    const { callId } = done(
      await go.bridge.call(turn.turn, "request-1", callDigest),
    );
    expect(done(await go.bridge.lost(turn.turn, turn.round))).toEqual({
      ended: true,
      code: "FAROL_HOST_DELIVERY_LOST",
      callId,
    });
  });

  it("tells the desktop that a turn's lifetime passed", async () => {
    const go = await launch(state(), { expiryMs: 500 });
    const polling = go.bridge.poll();
    const turn = await go.started("thread-1");
    await until(() => go.seen.length > 0);
    expect(go.seen).toEqual([
      `ended ${turn.turn} ${turn.round} FAROL_TURN_EXPIRED`,
    ]);
    go.bridge.close();
    await end(open.pop()!, true);
    await polling;
  });

  it("refuses the sixth task and leaves its thread free", async () => {
    const go = await launch(state());
    for (let i = 1; i <= 5; i++) await go.started(`thread-${i}`);
    const sixth = await go.admitted("thread-6");
    expect(await go.bridge.begin(sixth.turn)).toEqual({
      status: "refused",
      code: "TASK_CAPACITY_REACHED",
    });
    expect(await go.held("thread-6")).toBe(false);
    expect(existsSync(go.record(sixth.key))).toBe(false);
  });

  // The record the desktop app's provider writes today and the one Go writes
  // have one name below one state directory.
  it("reads the records of today's journal and writes where it reads", async () => {
    const root = state();
    const identity = '{"threadId":"thread-1","turnId":"turn-1"}';
    let owner: RouteTurnOwner | undefined;
    const runtime = await startRouteBRuntime({
      ready: () => true,
      stateRoot: root,
      surfaces: {
        surfaceFor: async () => ({ ok: false, code: "UNUSED" }),
      },
      compaction: {
        compact: async () => {
          throw new Error("unused");
        },
      },
      wrapOwner: (local) => (owner = local),
    });
    const today = async (of: string) => {
      const receipt = await owner!.receive({
        thread: "thread-1",
        identity: of,
        key: sha256(of),
        binding: sha256("binding"),
        mentions: [],
      });
      if (receipt.kind !== "new") throw new Error(receipt.kind);
      const answer = await owner!.admit(receipt.turn, sha256("intent"));
      await owner!.abandon(receipt.turn);
      return answer;
    };
    expect(await today(identity)).toEqual({ kind: "admitted" });
    expect(readdirSync(join(root, "provider-turns"))).toEqual([
      `${sha256(identity)}.json`,
    ]);

    const go = await launch(root);
    const admit = async (of: string, intent: string) => {
      const receipt = done(
        await go.bridge.receive({
          ...go.request("thread-1", "unused"),
          key: sha256(of),
        }),
      );
      const answer = await go.bridge.admit(receipt.turn, sha256(intent));
      return answer;
    };
    expect(await admit(identity, "intent")).toEqual({
      status: "refused",
      code: "FAROL_TURN_ALREADY_SUBMITTED",
    });
    expect(await admit(identity, "another")).toEqual({
      status: "refused",
      code: "FAROL_TURN_INTENT_CONFLICT",
    });
    const fresh = '{"threadId":"thread-1","turnId":"turn-2"}';
    expect((await admit(fresh, "intent")).status).toBe("done");
    expect(await today(fresh)).toEqual({
      kind: "refused",
      code: "FAROL_TURN_ALREADY_SUBMITTED",
    });
    await runtime.close();
  });
});

// The table of modules/chat/desktop/route: what Go holds after an answer was
// lost, and the call that frees it. The rows with nothing held are not here.
describe("a lost answer of the Go turn service", () => {
  it("receive holds the thread for the launch", async () => {
    const go = await launch(state());
    go.lose.add("chat.route.receive");
    expect((await go.bridge.receive(go.request("t", "first"))).status).toBe(
      "lost",
    );
    expect(await go.held("t")).toBe(true);
    expect(await go.bridge.summarize("t")).toEqual({
      status: "refused",
      code: "FAROL_COMPACTION_TURN_ACTIVE",
    });
  });

  it("admit leaves an admitted turn that lost ends", async () => {
    const go = await launch(state());
    const turn = await go.received("t");
    go.lose.add("chat.route.admit");
    expect((await go.bridge.admit(turn.turn, sha256("intent"))).status).toBe(
      "lost",
    );
    expect(existsSync(go.record(turn.key))).toBe(true);
    expect(await go.held("t")).toBe(true);
    expect(done(await go.bridge.lost(turn.turn, turn.round)).ended).toBe(true);
    expect(await go.held("t")).toBe(false);
  });

  it("begin leaves a claimed turn and a running task that refuse ends", async () => {
    const go = await launch(state());
    const turn = await go.admitted("t");
    go.lose.add("chat.route.begin");
    expect((await go.bridge.begin(turn.turn)).status).toBe("lost");
    expect(await go.task("t")).toMatchObject({ lifecycle: "running" });
    done(await go.bridge.refuse(turn.turn, "ROUTE_B_REFUSED"));
    expect(await go.held("t")).toBe(false);
    // As after any refusal: running, with nothing in flight.
    expect(await go.task("t")).toMatchObject({ lifecycle: "running" });
    expect(await go.inFlight("t")).toBe(false);
  });

  it("start leaves a launched turn that settle ends", async () => {
    const go = await launch(state());
    const turn = await go.admitted("t");
    done(await go.bridge.begin(turn.turn));
    go.lose.add("chat.route.start");
    expect((await go.bridge.start(turn.turn)).status).toBe("lost");
    expect(await go.inFlight("t")).toBe(true);
    done(await go.bridge.settle(turn.turn, unsent));
    expect(await go.held("t")).toBe(false);
    expect(await go.inFlight("t")).toBe(false);
  });

  it("call leaves a call that lost rejects", async () => {
    const go = await launch(state());
    const turn = await go.sent("t");
    go.lose.add("chat.route.call");
    expect((await go.bridge.call(turn.turn, "r", callDigest)).status).toBe(
      "lost",
    );
    expect(await go.bridge.call(turn.turn, "s", callDigest)).toEqual({
      status: "refused",
      code: "FAROL_TOOL_CALL_STATE_INVALID",
    });
    expect(done(await go.bridge.lost(turn.turn, turn.round)).callId).not.toBe(
      null,
    );
  });

  it("output leaves an accepted output that settle ends", async () => {
    const go = await launch(state());
    const turn = await go.sent("t");
    const { callId } = done(await go.bridge.call(turn.turn, "r", callDigest));
    done(await go.bridge.finish(turn.turn, turn.round));
    go.lose.add("chat.route.output");
    expect(
      (await go.bridge.output(turn.turn, replay(turn.key, callId))).status,
    ).toBe("lost");
    done(await go.bridge.settle(turn.turn, unknown));
    expect(await go.held("t")).toBe(false);
  });

  it("grant counts as a possible Send, so settle keeps the record", async () => {
    const go = await launch(state());
    const turn = await go.started("t");
    go.lose.add("chat.route.grant");
    expect((await go.bridge.grant(turn.turn, turn.epoch)).status).toBe("lost");
    done(await go.bridge.settle(turn.turn, unsent));
    expect(existsSync(go.record(turn.key))).toBe(true);
    expect(await go.task("t")).toMatchObject({ lifecycle: "outcome_unknown" });
  });

  it("settle with a pending call leaves it to its output", async () => {
    const go = await launch(state());
    const turn = await go.sent("t");
    const { callId } = done(await go.bridge.call(turn.turn, "r", callDigest));
    done(await go.bridge.finish(turn.turn, turn.round));
    go.lose.add("chat.route.settle");
    expect((await go.bridge.settle(turn.turn, unknown)).status).toBe("lost");
    // The turn still waits for the call: its output hears how the page ended.
    expect(
      done(await go.bridge.output(turn.turn, replay(turn.key, callId))).verdict,
    ).toEqual({ kind: "failed", code: "CHATGPT_LOST" });
  });

  it("cancel leaves a Stop that ends with its answer and writes the task", async () => {
    let answer = (): void => {};
    const page = new Promise<RouteStopEvidence>((resolve) => {
      answer = () => resolve("cancelled");
    });
    const go = await launch(state(), { stop: () => page });
    const polling = go.bridge.poll();
    const turn = await go.sent("t");
    go.lose.add("chat.route.cancel");
    // The answer is dropped once it arrives, which is after the Stop's.
    const cancelled = go.bridge.cancel("t", turn.epoch);
    await until(() => go.seen.length > 0);
    answer();
    expect((await cancelled).status).toBe("lost");
    expect(await go.task("t")).toMatchObject({ lifecycle: "cancelled" });
    // Once for the lost answer and once for the write Go announces.
    await until(() => go.changes() >= 2);
    go.bridge.close();
    await end(open.pop()!, true);
    await polling;
  });

  it("summarize holds the thread for the launch", async () => {
    const go = await launch(state());
    go.lose.add("chat.route.summarize");
    expect((await go.bridge.summarize("t")).status).toBe("lost");
    expect(await go.bridge.summarize("t")).toEqual({
      status: "refused",
      code: "FAROL_COMPACTION_TURN_ACTIVE",
    });
  });

  it("next does not hand an item out again", async () => {
    const go = await launch(state(), { expiryMs: 200 });
    await go.started("t");
    // Taken by a poll whose answer nobody reads.
    const lost = await go.raw("chat.route.next", {});
    expect(JSON.stringify(lost.data)).toContain("FAROL_TURN_EXPIRED");
    // The next poll waits its whole time and has nothing.
    expect(await go.raw("chat.route.next", {})).toMatchObject({
      status: "ok",
      data: {},
    });
  }, 30_000);
});

// A refusal whose cause may have left something stored is lost, under its turn
// code, never refused. The turn is over all the same.
describe("an unproven refusal of the Go turn service", () => {
  const faults = () => mkdtempSync(join(directory, "faults-"));

  // What the store answers when a record's own sync fails, met here with a
  // record that cannot be read back: a real sync cannot be made to fail.
  it("a record not proven durable", async () => {
    const root = state();
    const go = await launch(root);
    const turn = await go.received("t");
    mkdirSync(join(root, "provider-turns"), { mode: 0o700 });
    writeFileSync(go.record(turn.key), "{", { mode: 0o600 });
    expect(await go.bridge.admit(turn.turn, sha256("intent"))).toEqual({
      status: "lost",
      code: "FAROL_TURN_STATE_UNKNOWN",
    });
    expect(await go.held("t")).toBe(false);
  });

  it("a task save that is not confirmed", async () => {
    const folder = faults();
    const go = await launch(state(), { faults: folder });
    const turn = await go.admitted("t");
    writeFileSync(join(folder, "unconfirmed"), "");
    expect(await go.bridge.begin(turn.turn)).toEqual({
      status: "lost",
      code: "TASK_STATE_UNCONFIRMED",
    });
    expect(await go.held("t")).toBe(false);
    expect(go.changes()).toBe(1);
  });

  it("a task write past its bound, which Go then leaves idle and announces", async () => {
    const folder = faults();
    const go = await launch(state(), { faults: folder });
    const polling = go.bridge.poll();
    const turn = await go.admitted("t");
    writeFileSync(join(folder, "hold"), "");
    expect(await go.bridge.begin(turn.turn)).toEqual({
      status: "lost",
      code: "FAROL_TURN_STATE_UNKNOWN",
    });
    expect(await go.held("t")).toBe(false);
    // The thread takes no turn while that write is out.
    const next = await go.admitted("t", "second");
    expect(await go.bridge.begin(next.turn)).toEqual({
      status: "refused",
      code: "ROUTE_B_THREAD_BUSY",
    });
    const before = go.changes();
    rmSync(join(folder, "hold"));
    await until(() => go.changes() > before);
    await until(async () => {
      const task = await go.task("t");
      return task?.lifecycle === "idle" && task.turnInFlight !== true;
    });
    go.bridge.close();
    await end(open.pop()!, true);
    await polling;
  }, 30_000);
});
