import { describe, expect, it, vi } from "vitest";
import type { RouteBSurfaceAdmission } from "../runtime/route";
import type { RegistryAnswer, TaskOwner, TaskRef } from "./owner";
import { createTurnLifecycle, type TurnLifecyclePorts } from "./turns";
import { turnOwner } from "../../../tests/support/tasks";

// The lifecycle over a turn table, as the local owner holds it: `launch` opens a
// turn and puts it in flight, `settle` ends it and writes what the table says. A
// Cancel reads the route's epoch for the table, as the command and the owner do.
function overTable(
  ports: Omit<TurnLifecyclePorts, "owner"> & Parameters<typeof turnOwner>[0],
) {
  const { owner, table } = turnOwner(ports);
  const lifecycle = createTurnLifecycle({
    surfaceFor: ports.surfaceFor,
    epoch: ports.epoch,
    ended: ports.ended,
    endAdmission: ports.endAdmission,
    owner,
  });
  return {
    ...lifecycle,
    startCancel: (taskId: string) =>
      table.startCancel(taskId, ports.epoch(taskId)),
    finishCancel: (
      ticket: ReturnType<typeof table.startCancel>,
      result: "cancelled" | "outcome_unknown",
    ) => table.finishCancel(ticket, ports.epoch(ticket.taskId), result),
    forget: table.forget,
  };
}

function build() {
  const written: string[] = [];
  // The route's page-turn epoch, as the route keeps it: advanced by the
  // admission of a turn and by nothing else, never cleared.
  const epochs = new Map<string, number>();
  const gone = new Set<string>();
  const ended: string[] = [];
  const flights: string[] = [];
  const lifecycle = overTable({
    surfaceFor: async (threadId) => {
      epochs.set(threadId, (epochs.get(threadId) ?? 0) + 1);
      return { ok: true, surface: {} as never };
    },
    apply: (taskId, value) => written.push(`${taskId}:${value}`),
    epoch: (taskId) => (gone.has(taskId) ? null : (epochs.get(taskId) ?? 0)),
    ended: () => undefined,
    endAdmission: (taskId) => ended.push(taskId),
    inFlight: (taskId, value) => flights.push(`${taskId}:${value}`),
  });
  const begin = (taskId = "t") => lifecycle.surfaces.surfaceFor(taskId);
  const settled = (state: "completed" | "outcome_unknown", taskId = "t") =>
    lifecycle.surfaces.settled?.(taskId, state);
  return { lifecycle, written, begin, settled, epochs, gone, ended, flights };
}

describe("turn lifecycle", () => {
  it("writes the settled state of a turn nobody cancelled", async () => {
    const h = build();
    await h.begin();
    await h.settled("completed");
    await h.begin();
    await h.settled("outcome_unknown");
    expect(h.written).toEqual(["t:idle", "t:outcome_unknown"]);
  });

  it("takes the route's epoch for a Cancel, with no turn in flight when no turn was admitted", async () => {
    const h = build();
    expect(h.lifecycle.startCancel("t")).toEqual({
      taskId: "t",
      epoch: 0,
      inFlight: false,
      settled: false,
    });
    await h.begin();
    expect(h.lifecycle.startCancel("t")).toEqual({
      taskId: "t",
      epoch: 1,
      inFlight: true,
      settled: false,
    });
    await h.settled("completed");
    // A turn that has settled is no longer one a Cancel starts on, but its
    // epoch is still the route's: "no turn" never reads as the start again.
    expect(h.lifecycle.startCancel("t")).toEqual({
      taskId: "t",
      epoch: 1,
      inFlight: false,
      settled: true,
    });
  });

  it("applies the Cancel of a task no turn was ever admitted for as it is, while no turn is admitted", async () => {
    const h = build();
    const ticket = h.lifecycle.startCancel("t");
    expect(h.lifecycle.finishCancel(ticket, "cancelled")).toBe(true);
    expect(h.lifecycle.finishCancel(ticket, "outcome_unknown")).toBe(true);
  });

  it("keeps a turn unknown after a Cancel of it ended unknown, and starts the next one clean", async () => {
    const h = build();
    await h.begin();
    const ticket = h.lifecycle.startCancel("t");
    expect(h.lifecycle.finishCancel(ticket, "outcome_unknown")).toBe(true);
    await h.settled("completed");
    expect(h.written).toEqual(["t:outcome_unknown"]);

    // The next turn starts clean.
    await h.begin();
    await h.settled("completed");
    expect(h.written).toEqual(["t:outcome_unknown", "t:idle"]);
  });

  it("never writes a Cancel over the result of a turn that settled before it started", async () => {
    for (const state of ["completed", "outcome_unknown"] as const) {
      const h = build();
      await h.begin();
      await h.settled(state);
      const ticket = h.lifecycle.startCancel("t");
      expect(h.lifecycle.finishCancel(ticket, "cancelled")).toBe(false);
      expect(h.lifecycle.finishCancel(ticket, "outcome_unknown")).toBe(false);
      expect(h.written).toEqual([
        state === "completed" ? "t:idle" : "t:outcome_unknown",
      ]);
    }
  });

  it("lets a confirmed Cancel stand over the abort's own settlement, in either order", async () => {
    const before = build();
    await before.begin();
    const first = before.lifecycle.startCancel("t");
    await before.settled("outcome_unknown");
    expect(before.lifecycle.finishCancel(first, "cancelled")).toBe(true);
    await before.settled("outcome_unknown");
    expect(before.written).toEqual(["t:outcome_unknown"]);

    const after = build();
    await after.begin();
    const second = after.lifecycle.startCancel("t");
    expect(after.lifecycle.finishCancel(second, "cancelled")).toBe(true);
    await after.settled("outcome_unknown");
    expect(after.written).toEqual([]);
  });

  it("does not let an unknown or stale Cancel overwrite another result", async () => {
    const h = build();
    await h.begin();
    const ticket = h.lifecycle.startCancel("t");
    await h.settled("completed");
    expect(h.lifecycle.finishCancel(ticket, "outcome_unknown")).toBe(false);
    await h.begin();
    expect(h.lifecycle.finishCancel(ticket, "cancelled")).toBe(false);
    expect(h.lifecycle.finishCancel(ticket, "outcome_unknown")).toBe(false);
    // The replaced turn's own settlement is not skipped.
    await h.settled("completed");
    expect(h.written).toEqual(["t:idle", "t:idle"]);
  });

  it("writes nothing for a Cancel that started with no turn once a turn was admitted", async () => {
    const h = build();
    const ticket = h.lifecycle.startCancel("t");
    await h.begin();
    expect(h.lifecycle.finishCancel(ticket, "cancelled")).toBe(false);
    expect(h.lifecycle.finishCancel(ticket, "outcome_unknown")).toBe(false);

    // A turn that had settled before the Cancel started keeps its result, and
    // the next turn takes the Cancel's write away as well.
    const settledFirst = build();
    await settledFirst.begin();
    await settledFirst.settled("completed");
    const second = settledFirst.lifecycle.startCancel("t");
    expect(settledFirst.lifecycle.finishCancel(second, "cancelled")).toBe(
      false,
    );
    await settledFirst.begin();
    expect(settledFirst.lifecycle.finishCancel(second, "cancelled")).toBe(
      false,
    );
  });

  it("writes nothing for a no-turn Cancel after a successor that was admitted, ran and ended", async () => {
    // The null-or-generation identity read "no turn" again here and let the
    // stale write through; the epoch is a different one.
    const h = build();
    await h.begin();
    await h.settled("completed");
    const ticket = h.lifecycle.startCancel("t");
    expect(ticket.inFlight).toBe(false);
    await h.begin();
    await h.settled("completed");
    expect(h.lifecycle.startCancel("t").inFlight).toBe(false);
    expect(h.lifecycle.finishCancel(ticket, "cancelled")).toBe(false);
    expect(h.lifecycle.finishCancel(ticket, "outcome_unknown")).toBe(false);
    expect(h.written).toEqual(["t:idle", "t:idle"]);
  });

  it("holds the epoch of an admission that has begun but not finished", async () => {
    // The route advances its epoch at the start of the admission; this
    // lifecycle's own `surfaceFor` is still pending, so the turn is not yet
    // known to it. A Cancel that started before is stale all the same, and one
    // that starts during belongs to the turn being admitted.
    const h = build();
    const before = h.lifecycle.startCancel("t");
    h.epochs.set("t", 1);
    expect(h.lifecycle.finishCancel(before, "outcome_unknown")).toBe(false);
    const during = h.lifecycle.startCancel("t");
    expect(during).toEqual({
      taskId: "t",
      epoch: 1,
      inFlight: true,
      settled: false,
    });
    expect(h.lifecycle.finishCancel(during, "outcome_unknown")).toBe(true);
    // That Cancel ended unknown for the turn in flight: its settlement can no
    // longer say it ended normally.
    await h.settled("completed");
    expect(h.written).toEqual(["t:outcome_unknown"]);
  });

  it("ends the route's wait for a turn when its admission is refused or the turn settles", async () => {
    const refused = overTable({
      ended: () => undefined,
      surfaceFor: async () => ({ ok: false, code: "TASK_ROUTE_BUSY" }),
      apply: () => undefined,
      epoch: () => 0,
      endAdmission: (taskId) => refusedEnded.push(taskId),
      inFlight: (taskId, value) => refusedFlights.push(`${taskId}:${value}`),
    });
    const refusedFlights: string[] = [];
    const refusedEnded: string[] = [];
    await refused.surfaces.surfaceFor("t");
    expect(refusedEnded).toEqual(["t"]);
    // A refused admission never opened a turn: nothing was ever in flight.
    expect(refusedFlights).toEqual([]);

    const h = build();
    await h.begin();
    expect(h.ended).toEqual([]);
    await h.settled("completed");
    expect(h.ended).toEqual(["t"]);
    // A turn that was cancelled also stops being waited for.
    await h.begin();
    h.lifecycle.finishCancel(h.lifecycle.startCancel("t"), "cancelled");
    await h.settled("outcome_unknown");
    expect(h.ended).toEqual(["t", "t"]);
  });

  it("reports a turn in flight from its admission until its settlement, whoever ends it", async () => {
    const h = build();
    await h.begin();
    expect(h.flights).toEqual(["t:true"]);
    await h.settled("completed");
    expect(h.flights).toEqual(["t:true", "t:false"]);

    // A turn the owner's Cancel confirmed is no longer in flight once its own
    // settlement arrives, though that settlement writes nothing.
    await h.begin();
    h.lifecycle.finishCancel(h.lifecycle.startCancel("t"), "cancelled");
    await h.settled("outcome_unknown");
    expect(h.flights).toEqual(["t:true", "t:false", "t:true", "t:false"]);

    // A turn kept unknown by its own Cancel stays in flight until it settles.
    await h.begin();
    h.lifecycle.finishCancel(h.lifecycle.startCancel("t"), "outcome_unknown");
    expect(h.flights.at(-1)).toBe("t:true");
    await h.settled("completed");
    expect(h.flights.at(-1)).toBe("t:false");
  });

  it("forgets a closed task", async () => {
    const h = build();
    await h.begin();
    const ticket = h.lifecycle.startCancel("t");
    h.lifecycle.forget("t");
    h.gone.add("t");
    expect(h.lifecycle.finishCancel(ticket, "cancelled")).toBe(false);
  });
});

// Quit's half: admission stops, and the end of every admitted turn is waited for.
describe("turn lifecycle at Quit", () => {
  function held() {
    const written: string[] = [];
    const flights: string[] = [];
    let route = true;
    let epoch = 0;
    const admissions: ((value: RouteBSurfaceAdmission) => void)[] = [];
    const surfaceFor = vi.fn(
      () =>
        new Promise<RouteBSurfaceAdmission>((resolve) => {
          epoch += 1;
          admissions.push(resolve);
        }),
    );
    const lifecycle = overTable({
      ended: () => undefined,
      surfaceFor,
      apply: (taskId, value) => written.push(`${taskId}:${value}`),
      epoch: () => (route ? epoch : null),
      endAdmission: () => {},
      inFlight: (taskId, value) => flights.push(`${taskId}:${value}`),
    });
    const ended = vi.fn();
    const close = () => void lifecycle.close().then(ended);
    const flush = () => new Promise((resolve) => setImmediate(resolve));
    const admit = { ok: true, surface: {} as never } as const;
    return {
      lifecycle,
      written,
      flights,
      admissions,
      surfaceFor,
      ended,
      close,
      flush,
      admit,
      disposeRoute: () => {
        route = false;
      },
    };
  }
  const refused = { ok: false, code: "TASK_ROUTE_UNAVAILABLE" };

  it("admits nothing from the call on, and ends at once with no turn", async () => {
    const h = held();
    h.close();
    expect(await h.lifecycle.surfaces.surfaceFor("t")).toEqual(refused);
    expect(h.surfaceFor).not.toHaveBeenCalled();
    await h.flush();
    expect(h.ended).toHaveBeenCalledOnce();
  });

  it("waits for each admitted turn's own end, after its route is gone", async () => {
    const h = held();
    for (const [index, thread] of ["one", "two"].entries()) {
      const turn = h.lifecycle.surfaces.surfaceFor(thread);
      h.admissions[index]!(h.admit);
      await turn;
    }
    h.close();
    h.close();
    h.disposeRoute();
    await h.lifecycle.surfaces.settled?.("one", "outcome_unknown");
    await h.flush();
    expect(h.ended).not.toHaveBeenCalled();
    await h.lifecycle.surfaces.settled?.("two", "completed");
    await h.flush();
    expect(h.ended).toHaveBeenCalledTimes(2);
    expect(h.written).toEqual(["one:outcome_unknown", "two:idle"]);
  });

  it("keeps what a Cancel found when the turn ends after its route is gone", async () => {
    for (const [result, written] of [
      ["cancelled", []],
      ["outcome_unknown", ["t:outcome_unknown"]],
    ] as const) {
      const h = held();
      const turn = h.lifecycle.surfaces.surfaceFor("t");
      h.admissions[0]!(h.admit);
      await turn;
      const ticket = h.lifecycle.startCancel("t");
      expect(h.lifecycle.finishCancel(ticket, result)).toBe(true);
      h.disposeRoute();
      await h.lifecycle.surfaces.settled?.("t", "completed");
      expect(h.written).toEqual(written);
    }
  });

  it.each([
    ["admitted", { ok: true, surface: {} as never }],
    [
      "saved and left without its surface",
      { ok: false, code: "TASK_SURFACE_UNREACHABLE" },
    ],
  ] as const)(
    "ends a turn %s only after Quit began, never submitted",
    async (_name, answer) => {
      const h = held();
      const turn = h.lifecycle.surfaces.surfaceFor("t");
      h.close();
      await h.flush();
      expect(h.ended).not.toHaveBeenCalled();
      h.admissions[0]!(answer);
      expect(await turn).toEqual(refused);
      expect(h.written).toEqual(["t:idle"]);
      expect(h.flights.at(-1)).toBe("t:false");
      await h.flush();
      expect(h.ended).toHaveBeenCalledOnce();
    },
  );

  it("writes nothing for a refused or failed admission, and stops waiting for it", async () => {
    const h = held();
    const refusal = h.lifecycle.surfaces.surfaceFor("t");
    h.close();
    h.admissions[0]!({ ok: false, code: "TASK_ROUTE_BUSY" });
    expect(await refusal).toEqual({ ok: false, code: "TASK_ROUTE_BUSY" });
    await h.flush();
    expect(h.ended).toHaveBeenCalledOnce();
    expect(h.written).toEqual([]);

    const broken = held();
    broken.surfaceFor.mockRejectedValueOnce(new Error("disk"));
    await expect(broken.lifecycle.surfaces.surfaceFor("t")).rejects.toThrow(
      "disk",
    );
    broken.close();
    await broken.flush();
    expect(broken.ended).toHaveBeenCalledOnce();
  });
});

describe("what the lifecycle names to the owner", () => {
  // `launch` is what the owner answers for one; `taskless` holds no task.
  function named(
    options: Readonly<{
      launch?: () => Promise<RegistryAnswer<never>>;
      taskless?: boolean;
    }> = {},
  ) {
    const calls: string[] = [];
    const ended: string[] = [];
    let turnId = "first";
    let epoch: number | null = 0;
    let admit!: (value: RouteBSurfaceAdmission) => void;
    const answer = async () => ({ status: "done", value: {} }) as never;
    const call = (name: string, task: TaskRef, at: number, rest = "") => {
      calls.push(`${name} ${task.turnId} ${at}${rest}`);
      return answer();
    };
    const owner: Pick<TaskOwner, "ref" | "launch" | "settle"> = {
      ref: (taskId) => (options.taskless ? null : { taskId, turnId }),
      launch: (task, at) => {
        const answered = call("launch", task, at);
        return options.launch?.() ?? answered;
      },
      settle: (task, at, result) => call("settle", task, at, ` ${result}`),
    };
    const lifecycle = createTurnLifecycle({
      surfaceFor: () =>
        new Promise((resolve) => {
          epoch = 3;
          admit = resolve;
        }),
      owner,
      epoch: () => epoch,
      ended: () => undefined,
      endAdmission: (taskId) => ended.push(taskId),
    });
    return {
      calls,
      ended,
      lifecycle,
      replace: (next: string) => (turnId = next),
      disposeRoute: () => (epoch = null),
      admit: () => admit({ ok: true, surface: {} as never }),
    };
  }

  it("names the task as it was held before the admission was awaited", async () => {
    const h = named();
    const turn = h.lifecycle.surfaces.surfaceFor("t");
    h.replace("second");
    h.admit();
    await turn;
    await h.lifecycle.surfaces.settled?.("t", "outcome_unknown");
    expect(h.calls).toEqual([
      "launch first 3",
      "settle first 3 outcome_unknown",
    ]);
  });

  it("settles with the epoch it launched with once the route is gone", async () => {
    const h = named();
    const turn = h.lifecycle.surfaces.surfaceFor("t");
    h.admit();
    await turn;
    h.disposeRoute();
    await h.lifecycle.surfaces.settled?.("t", "failed_before_submit");
    expect(h.calls).toEqual(["launch first 3", "settle first 3 completed"]);
  });

  const notSubmitted = { ok: false, code: "TASK_ROUTE_UNAVAILABLE" };
  const done = { status: "done", value: undefined as never } as const;
  // The owner's answer to a launch, given when the test says.
  function pending() {
    let give!: (answer: RegistryAnswer<never>) => void;
    const answer = new Promise<RegistryAnswer<never>>((yes) => (give = yes));
    return { launch: () => answer, give };
  }
  const flush = () => new Promise<void>((resolve) => setImmediate(resolve));
  async function closes(h: ReturnType<typeof named>): Promise<boolean> {
    let closed = false;
    void h.lifecycle.close().then(() => (closed = true));
    await flush();
    return closed;
  }

  it("submits the turn only once its launch is answered", async () => {
    const owner = pending();
    const h = named({ launch: owner.launch });
    let admitted: RouteBSurfaceAdmission | undefined;
    const turn = h.lifecycle.surfaces
      .surfaceFor("t")
      .then((value) => (admitted = value));
    h.admit();
    await flush();
    expect(admitted).toBeUndefined();
    owner.give(done);
    await turn;
    expect(admitted).toMatchObject({ ok: true });
    expect(h.ended).toEqual([]);
  });

  it.each<[string, () => Promise<RegistryAnswer<never>>]>([
    ["refused", async () => ({ status: "refused", code: "TASK_TURN_STALE" })],
    [
      "unavailable",
      async () => ({ status: "unavailable", code: "TASK_STATE_UNAVAILABLE" }),
    ],
    [
      "unknown",
      async () => ({
        status: "unknown",
        code: "TASK_STATE_UNCONFIRMED",
        seen: null as never,
      }),
    ],
    [
      "rejected",
      async () => {
        throw new Error("GONE");
      },
    ],
  ])("never submits a turn whose launch is %s", async (_, launch) => {
    const h = named({ launch });
    const turn = h.lifecycle.surfaces.surfaceFor("t");
    h.admit();
    await expect(turn).resolves.toEqual(notSubmitted);
    expect(h.calls).toEqual(["launch first 3", "settle first 3 completed"]);
    expect(h.ended).toEqual(["t"]);
    expect(await closes(h)).toBe(true);
  });

  it("never submits a turn of no task", async () => {
    const h = named({ taskless: true });
    const turn = h.lifecycle.surfaces.surfaceFor("t");
    h.admit();
    await expect(turn).resolves.toEqual(notSubmitted);
    expect(h.calls).toEqual([]);
    expect(h.ended).toEqual(["t"]);
    expect(await closes(h)).toBe(true);
  });

  it("never submits a turn Quit began on while its launch was out", async () => {
    const owner = pending();
    const h = named({ launch: owner.launch });
    const turn = h.lifecycle.surfaces.surfaceFor("t");
    h.admit();
    await flush();
    expect(await closes(h)).toBe(false);
    owner.give(done);
    await expect(turn).resolves.toEqual(notSubmitted);
    expect(h.calls).toEqual(["launch first 3", "settle first 3 completed"]);
    expect(await closes(h)).toBe(true);
  });
});

describe("the epoch an admission took", () => {
  const task = { taskId: "t", sessionId: "t", turnId: "turn" } as TaskRef;
  const done = { status: "done", value: undefined } as never;

  it.each([
    ["a settled turn", { ok: true, surface: {} }, ["launch 7", "settle 7"]],
    ["a refused admission", { ok: false, code: "TASK_CAPACITY_REACHED" }, []],
    [
      "a surface that would not open",
      { ok: false, code: "TASK_SURFACE_UNREACHABLE" },
      ["settle 7"],
    ],
    ["a thrown admission", null, []],
  ])("is kept no longer than %s", async (_name, answer, calls) => {
    // As the thread assembly keeps it.
    const admitted = new Map<string, number>();
    const seen: string[] = [];
    let held: TaskRef | null = null;
    const lifecycle = createTurnLifecycle({
      surfaceFor: async (threadId) => {
        admitted.set(threadId, 7);
        if (!answer) throw new Error("refused");
        held = task;
        return answer as RouteBSurfaceAdmission;
      },
      owner: {
        ref: () => held,
        launch: async (_task, epoch) => {
          seen.push(`launch ${String(epoch)}`);
          return done;
        },
        settle: async (_task, epoch) => {
          seen.push(`settle ${String(epoch)}`);
          return done;
        },
      },
      epoch: (taskId) => admitted.get(taskId) ?? null,
      ended: (taskId) => admitted.delete(taskId),
      endAdmission: () => undefined,
    });
    const admission = lifecycle.surfaces.surfaceFor("t").catch(() => null);
    if ((await admission)?.ok) {
      await lifecycle.surfaces.settled?.("t", "completed");
    }
    expect(seen).toEqual(calls);
    expect([...admitted]).toEqual([]);
  });
});
