import { describe, expect, it } from "vitest";
import { BridgeError } from "../bridge/client.ts";
import { createRestartPolicy, type RestartDecision } from "./restart";

// The rule over a clock and conditions the test moves. No core is started.

function setup({ finished = true } = {}) {
  const state = {
    now: 1_000,
    quitting: false,
    updating: false,
    leaseHeld: false,
  };
  const policy = createRestartPolicy({
    now: () => state.now,
    quitting: () => state.quitting,
    updating: () => state.updating,
    leaseHeld: () => state.leaseHeld,
  });
  if (finished) policy.startupFinished();
  /** Waits as told until the policy answers something else. */
  function follow(decision: RestartDecision) {
    let answer = decision;
    let waited = 0;
    while (answer.kind === "after") {
      state.now += answer.ms;
      waited += answer.ms;
      answer = policy.look();
    }
    return { ...answer, waited };
  }
  /** One crash of the running engine whose restart succeeds. */
  function crash() {
    const answer = follow(policy.lost(true));
    if (answer.kind === "start") policy.started();
    return answer;
  }
  return { state, policy, follow, crash };
}

const start = { kind: "start" } as const;
const wait = { kind: "wait" } as const;
const refused = { kind: "stop", cause: "refused" } as const;
const budget = { kind: "stop", cause: "budget" } as const;
const death = new BridgeError("unknown", "backend_unavailable");

describe("restart budget", () => {
  it("starts at once, after 2 s, after 10 s, and stops at the fourth crash", () => {
    const { crash, policy, state } = setup();
    expect(crash()).toEqual({ ...start, waited: 0 });
    expect(crash()).toEqual({ ...start, waited: 2_000 });
    expect(crash()).toEqual({ ...start, waited: 10_000 });
    expect(crash()).toEqual({ ...budget, waited: 0 });
    // The stop stays when the old starts are long past.
    state.now += 3_600_000;
    expect(policy.look()).toEqual(budget);
    expect(policy.lost(true)).toEqual(budget);
  });

  it("counts only the starts of the last 10 minutes", () => {
    const { crash, state } = setup();
    crash();
    state.now += 300_000;
    crash();
    crash();
    state.now += 300_000;
    // The first start is now older than the window, the other two are not.
    expect(crash()).toEqual({ ...start, waited: 10_000 });
    state.now += 600_001;
    expect(crash()).toEqual({ ...start, waited: 0 });
  });

  it("allows one start for each decision", () => {
    const { policy } = setup();
    expect(policy.lost(true)).toEqual(start);
    expect(policy.look()).toEqual(wait);
    expect(policy.started()).toEqual(wait);
    expect(policy.look()).toEqual(wait);
  });

  it("gives the owner one start past the budget or a refusal", () => {
    const { crash, policy, follow } = setup();
    expect(policy.again()).toEqual(wait);
    crash();
    crash();
    crash();
    crash();
    expect(follow(policy.again())).toEqual({ ...start, waited: 0 });
    policy.started();
    expect(crash()).toEqual({ ...budget, waited: 0 });
    expect(follow(policy.again())).toEqual({ ...start, waited: 0 });
    expect(
      policy.startFailed(new BridgeError("refused", "core_host_artifact")),
    ).toEqual(refused);
    expect(policy.again()).toEqual(start);
  });
});

describe("restart refusals and failures", () => {
  it.each([
    ["artifact", new BridgeError("refused", "core_host_artifact_mismatch")],
    ["attestation", new BridgeError("refused", "shell_runtime_unqualified")],
    ["profile", new BridgeError("unknown", "native_profile_storage_invalid")],
    ["resources", new BridgeError("unavailable", "core_resources_unqualified")],
    ["handshake", new BridgeError("refused", "backend_unavailable")],
    ["spawn", new BridgeError("unavailable", "backend_unavailable")],
    ["publication", new BridgeError("refused", "computer_publication_failed")],
    ["foreign", new Error("boom")],
  ])("does not try a refused start again: %s", (_name, error) => {
    const { policy, state } = setup();
    expect(policy.lost(true)).toEqual(start);
    expect(policy.startFailed(error)).toEqual(refused);
    state.now += 3_600_000;
    expect(policy.look()).toEqual(refused);
    expect(policy.lost(true)).toEqual(refused);
    expect(policy.observed()).toEqual(refused);
  });

  it.each([
    death,
    new BridgeError("unknown", "transport_ended"),
    new BridgeError("unknown", "response_timeout"),
    new BridgeError("unavailable", "shell_metadata_startup_timeout"),
    new BridgeError("unknown", "computer_publication_failed"),
    // The exit of a fresh session's child was observed, and was not clean.
    new BridgeError("unknown", "fresh_session_terminal_unconfirmed"),
  ])("counts a died or silent child against the budget: $code", (error) => {
    const { policy, follow } = setup();
    expect(policy.lost(true)).toEqual(start);
    expect(follow(policy.startFailed(error))).toEqual({
      ...start,
      waited: 2_000,
    });
    expect(follow(policy.startFailed(error))).toEqual({
      ...start,
      waited: 10_000,
    });
    expect(policy.startFailed(error)).toEqual(budget);
  });

  it("counts a failed later step as one start", () => {
    const { policy, follow } = setup();
    expect(policy.lost(true)).toEqual(start);
    expect(follow(policy.stepFailed(true))).toEqual({
      ...start,
      waited: 2_000,
    });
    expect(policy.stepFailed(false)).toEqual(wait);
    expect(follow(policy.observed())).toEqual({ ...start, waited: 10_000 });
    expect(policy.stepFailed(true)).toEqual(budget);
  });

  // The ways the exit of the new child can be told before its start ends.
  const told: [string, (policy: ReturnType<typeof setup>["policy"]) => void][] =
    [
      ["at once", (policy) => policy.lost(true)],
      [
        "as a second report",
        (policy) => {
          policy.lost(false);
          policy.lost(true);
        },
      ],
      [
        "after the loss",
        (policy) => {
          policy.lost(false);
          policy.observed();
        },
      ],
      ["alone", (policy) => policy.observed()],
    ];

  it.each(told)("keeps an exit seen %s when the start fails", (_name, tell) => {
    for (const code of [
      "backend_cleanup_unconfirmed",
      "backend_terminal_unobserved",
    ]) {
      const { policy, follow } = setup();
      expect(policy.lost(true)).toEqual(start);
      tell(policy);
      const failed = policy.startFailed(new BridgeError("unknown", code));
      expect(follow(failed)).toEqual({ ...start, waited: 2_000 });
    }
  });

  it.each(told)("keeps an exit seen %s when a step fails", (_name, tell) => {
    const { policy, follow } = setup();
    expect(policy.lost(true)).toEqual(start);
    tell(policy);
    expect(follow(policy.stepFailed(false))).toEqual({
      ...start,
      waited: 2_000,
    });
  });

  it.each(told)(
    "takes an exit seen %s as a loss once started",
    (_name, tell) => {
      const { policy, follow } = setup();
      expect(policy.lost(true)).toEqual(start);
      tell(policy);
      expect(follow(policy.started())).toEqual({ ...start, waited: 2_000 });
    },
  );

  it("does not forget a core lost before its start was finished", () => {
    const { policy, follow } = setup();
    expect(policy.lost(true)).toEqual(start);
    expect(policy.lost(false)).toEqual(wait);
    expect(policy.started()).toEqual(wait);
    expect(follow(policy.observed())).toEqual({ ...start, waited: 2_000 });
    expect(policy.lost(false)).toEqual(wait);
    expect(policy.observed()).toEqual(wait);
    expect(follow(policy.started())).toEqual({ ...start, waited: 10_000 });
  });
});

describe("restart waits", () => {
  it("starts nothing until the old child's exit is observed", () => {
    const { policy, state } = setup();
    expect(policy.lost(false)).toEqual(wait);
    state.now += 3_600_000;
    expect(policy.look()).toEqual(wait);
    expect(policy.observed()).toEqual(start);
  });

  it("takes a second, observed end of the same core as its exit", () => {
    const { policy } = setup();
    expect(policy.lost(false)).toEqual(wait);
    expect(policy.lost(false)).toEqual(wait);
    expect(policy.lost(true)).toEqual(start);
  });

  it.each([
    "backend_cleanup_unconfirmed",
    "backend_terminal_unobserved",
  ] as const)("waits for the exit of a failed start: %s", (code) => {
    const { policy, follow, state } = setup();
    expect(policy.lost(true)).toEqual(start);
    expect(policy.startFailed(new BridgeError("unknown", code))).toEqual(wait);
    state.now += 3_600_000;
    expect(policy.look()).toEqual(wait);
    // The failed start is an hour old by now, so no delay is left of it.
    expect(follow(policy.observed())).toEqual({ ...start, waited: 0 });
  });

  it("never starts once Quit has begun", () => {
    const { policy, state } = setup();
    expect(policy.lost(false)).toEqual(wait);
    state.quitting = true;
    expect(policy.observed()).toEqual(wait);
    state.now += 3_600_000;
    expect(policy.look()).toEqual(wait);
    expect(policy.again()).toEqual(wait);
  });

  it("drops a delayed start when Quit begins in the delay", () => {
    const { crash, policy, state } = setup();
    crash();
    expect(policy.lost(true)).toEqual({ kind: "after", ms: 2_000 });
    state.quitting = true;
    state.now += 2_000;
    expect(policy.look()).toEqual(wait);
  });

  it("starts after an update lets go", () => {
    const { policy, state } = setup();
    state.updating = true;
    expect(policy.lost(true)).toEqual({ kind: "after", ms: 1_000 });
    state.now += 60_000;
    expect(policy.look()).toEqual({ kind: "after", ms: 1_000 });
    state.updating = false;
    expect(policy.look()).toEqual(start);
  });

  it("never starts when the update goes on to replace the app", () => {
    const { policy, state } = setup();
    state.updating = true;
    policy.lost(true);
    state.quitting = true;
    expect(policy.look()).toEqual(wait);
    state.updating = false;
    expect(policy.look()).toEqual(wait);
  });

  it("looks once more in the tick of the spawn", () => {
    const { policy } = setup();
    expect(policy.spawning()).toEqual(wait);
    expect(policy.lost(true)).toEqual(start);
    expect(policy.spawning()).toEqual(start);
    expect(policy.started()).toEqual(wait);
  });

  it.each(["updating", "leaseHeld"] as const)(
    "gives a start back, uncounted, when %s came before the spawn",
    (held) => {
      const { policy, state, follow } = setup();
      expect(policy.lost(true)).toEqual(start);
      state[held] = true;
      expect(policy.spawning()).toEqual({ kind: "after", ms: 1_000 });
      state[held] = false;
      // Still the first start of the window: no delay.
      expect(follow(policy.look())).toEqual({ ...start, waited: 0 });
      expect(policy.spawning()).toEqual(start);
    },
  );

  it("spawns nothing once Quit has begun after the start was allowed", () => {
    const { policy, state } = setup();
    expect(policy.lost(true)).toEqual(start);
    state.quitting = true;
    expect(policy.spawning()).toEqual(wait);
    expect(policy.look()).toEqual(wait);
  });

  it("does not start while another holds the promotion lease", () => {
    const { policy, state } = setup();
    state.leaseHeld = true;
    expect(policy.lost(true)).toEqual({ kind: "after", ms: 1_000 });
    state.now += 60_000;
    expect(policy.look()).toEqual({ kind: "after", ms: 1_000 });
    state.leaseHeld = false;
    expect(policy.look()).toEqual(start);
  });

  it("starts nothing while startup has not finished", () => {
    const { policy, state } = setup({ finished: false });
    expect(policy.lost(true)).toEqual(wait);
    state.now += 3_600_000;
    expect(policy.look()).toEqual(wait);
    expect(policy.again()).toEqual(wait);
  });

  it("rules on an earlier loss once startup has finished", () => {
    const early = setup({ finished: false }).policy;
    early.lost(true);
    early.startupFinished();
    expect(early.look()).toEqual(start);

    const both = setup({ finished: false }).policy;
    both.lost(false);
    both.lost(true);
    both.startupFinished();
    expect(both.look()).toEqual(start);

    const late = setup({ finished: false }).policy;
    late.lost(false);
    late.startupFinished();
    expect(late.look()).toEqual(wait);
    expect(late.lost(true)).toEqual(start);
  });
});
