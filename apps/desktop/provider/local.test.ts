// Each step that reads and changes together is one method: two questions asked
// in the same tick are told apart, with nothing to overtake in between.
import { describe, expect, it, vi } from "vitest";

import { localOwner } from "./local";
import type { PageEnd, Replay, RouteTurnOwner, TurnRequest } from "./owner";
import { RouteBAdmission } from "./threads";

const sha = (digit: string) => digit.repeat(64);

function request(turn: string, thread = "thread"): TurnRequest {
  return {
    thread,
    identity: turn,
    key: turn.padStart(64, "0"),
    binding: sha("b"),
    mentions: [],
  };
}

const completed: PageEnd = { state: "completed", code: null, matches: true };
const nothing: PageEnd = {
  state: "not_submitted",
  code: "CHATGPT_SUBMIT_UNAVAILABLE",
  matches: true,
};

function compose(release: () => Promise<void> = async () => undefined) {
  const journal = {
    admit: vi.fn(async () => "admitted" as const),
    release: vi.fn(release),
  };
  const threads = new RouteBAdmission();
  return { journal, owner: localOwner({ journal, threads }), threads };
}

async function received(owner: RouteTurnOwner, turn: string, thread?: string) {
  const receipt = await owner.receive(request(turn, thread));
  if (receipt.kind !== "new") throw new Error("FIXTURE_NOT_RECEIVED");
  return receipt.turn;
}

async function started(owner: RouteTurnOwner, turn = "a", thread?: string) {
  const ref = await received(owner, turn, thread);
  await owner.admit(ref, sha("1"));
  await owner.claim(ref);
  await owner.start(ref);
  return ref;
}

const issue = (owner: RouteTurnOwner, ref: number, entropy = "1") =>
  owner.call(ref, { entropy: entropy.repeat(16), digest: sha("c") });

function replay(callId: string, turn = "a"): Replay {
  return {
    key: turn.padStart(64, "0"),
    binding: sha("b"),
    unreadable: false,
    calls: [{ id: callId, digest: sha("c") }],
    outputs: [{ id: callId, digest: sha("d") }],
  };
}

function gate() {
  let open!: () => void;
  const closed = new Promise<void>((resolve) => {
    open = resolve;
  });
  return { open, closed };
}

describe("today's Route B turn owner", () => {
  it("holds the thread in the step that receives, before any summary", async () => {
    const { owner } = compose();

    const receiving = owner.receive(request("a"));
    const summary = owner.summarize("thread");

    await expect(receiving).resolves.toMatchObject({ kind: "new" });
    await expect(summary).resolves.toEqual({
      kind: "refused",
      code: "FAROL_COMPACTION_TURN_ACTIVE",
    });
    expect(owner.held("thread")).toBe(true);
  });

  it("gives one of two turns asking at once the thread, and releases the other's record", async () => {
    const { owner, journal } = compose();
    const first = await received(owner, "a");
    const second = await received(owner, "b");
    await owner.admit(first, sha("1"));
    await owner.admit(second, sha("2"));

    const claims = await Promise.all([owner.claim(first), owner.claim(second)]);

    expect(claims).toEqual([
      { kind: "claimed" },
      { kind: "refused", code: "ROUTE_B_THREAD_BUSY" },
    ]);
    expect(journal.release.mock.calls).toEqual([["b"]]);
  });

  it("issues one of two calls asked for at once", async () => {
    const { owner } = compose();
    const ref = await started(owner);

    const calls = await Promise.all([
      issue(owner, ref, "1"),
      issue(owner, ref, "2"),
    ]);

    expect(calls.map(({ kind }) => kind)).toEqual(["issued", "refused"]);
  });

  it("takes one of two copies of an output", async () => {
    const { owner } = compose();
    const ref = await started(owner);
    const call = await issue(owner, ref);
    if (call.kind !== "issued") throw new Error("FIXTURE_NOT_ISSUED");

    const replies = await Promise.all([
      owner.output(ref, replay(call.callId)),
      owner.output(ref, replay(call.callId)),
    ]);

    expect(replies).toEqual([
      { kind: "accepted", callId: call.callId, verdict: null },
      { kind: "refused", reason: "FAROL_CONTINUATION_STATE_INVALID" },
    ]);
  });

  it("settles in one step: nothing that comes after changes how the turn ended", async () => {
    const { owner } = compose();
    const ref = await started(owner);
    await owner.deliver(ref, true);

    const settling = owner.settle(ref, completed);
    const late = [
      owner.broken(ref),
      owner.end(ref, "expired"),
      issue(owner, ref),
    ] as const;

    await expect(settling).resolves.toEqual({
      acknowledge: true,
      host: { kind: "completed" },
    });
    await expect(late[2]).resolves.toEqual({
      kind: "refused",
      code: "FAROL_TOOL_CALL_STATE_INVALID",
    });
    expect(owner.held("thread")).toBe(false);
  });

  it("answers a settlement only once the record is removed, with the turn already ended", async () => {
    const removed = gate();
    const { owner } = compose(() => removed.closed);
    const ref = await started(owner);
    let answered = false;

    const settling = owner.settle(ref, nothing).then((settlement) => {
      answered = true;
      return settlement;
    });
    await new Promise<void>((resolve) => setImmediate(resolve));

    expect(answered).toBe(false);
    // The host side is still open, and the page side takes nothing more.
    await expect(owner.receive(request("a"))).resolves.toEqual({
      kind: "refused",
      code: "FAROL_CONTINUATION_REQUIRED",
    });
    await expect(owner.deliver(ref, true)).resolves.toBe("broken");
    await expect(issue(owner, ref)).resolves.toMatchObject({
      kind: "refused",
    });
    expect(owner.held("thread")).toBe(true);
    removed.open();
    await expect(settling).resolves.toEqual({
      acknowledge: false,
      host: { kind: "failed", code: "CHATGPT_SUBMIT_UNAVAILABLE" },
    });
    expect(owner.held("thread")).toBe(false);
  });

  it("releases the record of a turn the task refused before it answers", async () => {
    const removed = gate();
    const { owner, journal } = compose(() => removed.closed);
    const ref = await received(owner, "a");
    await owner.admit(ref, sha("1"));
    await owner.claim(ref);
    let answered = false;

    const refusing = owner.refuse(ref, "TASK_CAPACITY_REACHED").then((host) => {
      answered = true;
      return host;
    });
    await new Promise<void>((resolve) => setImmediate(resolve));

    expect(answered).toBe(false);
    expect(journal.release).toHaveBeenCalledTimes(1);
    removed.open();
    await expect(refusing).resolves.toEqual({
      kind: "failed",
      code: "TASK_CAPACITY_REACHED",
    });
  });

  it("counts eight admitted turns, and a reservation as none", async () => {
    const { owner } = compose();
    const reserved = await Promise.all(
      Array.from({ length: 10 }, (_, index) =>
        received(owner, `t${index}`, `thread-${index}`),
      ),
    );
    for (const ref of reserved.slice(0, 8)) await owner.admit(ref, sha("1"));

    await expect(owner.receive(request("z"))).resolves.toEqual({
      kind: "refused",
      code: "FAROL_PROVIDER_BUSY",
    });
  });

  it("releases the record for a host that left before the run, not for one lost later", async () => {
    const { owner, journal } = compose();
    const unstarted = await received(owner, "a");
    await owner.admit(unstarted, sha("1"));
    await owner.end(unstarted, "unstarted");
    expect(journal.release.mock.calls).toEqual([["a"]]);
    expect(owner.held("thread")).toBe(false);

    const lost = await started(owner, "b");
    await owner.end(lost, "lost");
    expect(journal.release).toHaveBeenCalledTimes(1);
    // The page still runs: its thread stays held until it returns.
    expect(owner.held("thread")).toBe(true);
    await expect(owner.settle(lost, completed)).resolves.toEqual({
      acknowledge: false,
      host: { kind: "ended" },
    });
    expect(owner.held("thread")).toBe(false);
  });

  it("gives up only a request whose record was never asked for", async () => {
    const { owner } = compose();
    const abandoned = await received(owner, "a");
    await owner.abandon(abandoned);
    expect(owner.held("thread")).toBe(false);
    await expect(owner.admit(abandoned, sha("1"))).resolves.toEqual({
      kind: "refused",
      code: "FAROL_TURN_STATE_INVALID",
    });

    const admitted = await received(owner, "b");
    await owner.admit(admitted, sha("1"));
    await owner.abandon(admitted);
    await expect(owner.claim(admitted)).resolves.toEqual({ kind: "claimed" });
  });

  it("claims nothing for an ended host side, and drops the record", async () => {
    const { owner, journal } = compose();
    const ref = await received(owner, "a");
    await owner.admit(ref, sha("1"));
    await owner.end(ref, "lost");

    await expect(owner.claim(ref)).resolves.toEqual({
      kind: "refused",
      code: "FAROL_TURN_STATE_INVALID",
    });
    expect(journal.release.mock.calls).toEqual([["a"]]);
    expect(owner.held("thread")).toBe(false);
  });

  it("starts nothing for an ended host side, and takes its page's end", async () => {
    const { owner, journal } = compose();
    const ref = await received(owner, "a");
    await owner.admit(ref, sha("1"));
    await owner.claim(ref);
    await owner.close();

    await expect(owner.start(ref)).resolves.toEqual({
      kind: "refused",
      code: "FAROL_TURN_STATE_INVALID",
    });
    await owner.settle(ref, nothing);
    expect(journal.release.mock.calls).toEqual([["a"]]);
    expect(owner.held("thread")).toBe(false);
  });

  it("closes every host side and leaves running pages their threads", async () => {
    const { owner } = compose();
    const ref = await started(owner);
    await issue(owner, ref);

    await owner.close();

    expect(owner.held("thread")).toBe(true);
    await expect(owner.settle(ref, completed)).resolves.toEqual({
      acknowledge: false,
      host: { kind: "ended" },
    });
    expect(owner.held("thread")).toBe(false);
  });
});
