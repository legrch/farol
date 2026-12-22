import { describe, expect, it } from "vitest";
import {
  agentCells,
  chatTaskCells,
  authorityCells,
  connectorCells,
  createSlot,
  quitCells,
  recoveryCells,
  signInCells,
  taskCells,
} from "./state";

describe("quit cells", () => {
  it("starts untraced, in startup and not drained", () => {
    const quit = quitCells();
    expect(quit.trace.get()).toBeNull();
    expect(quit.tracePhase.get()).toBe("startup");
    expect(quit.drained.get()).toBe(false);
  });

  it("lets a getter lent before a write see it", () => {
    const quit = quitCells();
    const drained = () => quit.drained.get();
    quit.drained.set(true);
    quit.tracePhase.set("running");
    expect(drained()).toBe(true);
    expect(quit.tracePhase.get()).toBe("running");
  });

  it("gives each owner its own group", () => {
    const first = quitCells();
    first.drained.set(true);
    expect(quitCells().drained.get()).toBe(false);
  });
});

describe("slot", () => {
  it("takes its value once and is empty afterwards", () => {
    const slot = createSlot<number>();
    expect(slot.take()).toBeNull();
    slot.set(4);
    expect(slot.get()).toBe(4);
    expect(slot.take()).toBe(4);
    expect(slot.get()).toBeNull();
    expect(slot.take()).toBeNull();
  });

  it("keeps zero and accepts a value set after a take", () => {
    const slot = createSlot<number>();
    slot.set(0);
    expect(slot.take()).toBe(0);
    slot.set(1);
    expect(slot.take()).toBe(1);
  });
});

describe("sign-in cells", () => {
  it("starts with no attempt, outcome or check", () => {
    const signIn = signInCells();
    expect(signIn.outcome.get()).toBeNull();
    expect(signIn.check.get()).toBeNull();
    expect(signIn.generation.get()).toBe(0);
    expect(signIn.openGeneration.get()).toBeNull();
  });
});

describe("recovery cells", () => {
  it("starts with nothing recovered and deep tests not ready", () => {
    const recovery = recoveryCells();
    expect(recovery.task.get()).toBeNull();
    expect(recovery.observationPersisted.get()).toBe(false);
    expect(recovery.deepTests.get()).toEqual([]);
    expect(recovery.deepTestsReady.get()).toBe(false);
    expect(recovery.conversation.get()).toBeNull();
    expect(recovery.conversationStore.get()).toBeNull();
  });
});

describe("task cells", () => {
  it("starts with no store, nothing restored and a settled write chain", async () => {
    const task = taskCells();
    expect(task.store.get()).toBeNull();
    expect(task.registryRestored.get()).toBe(false);
    expect(task.countsBeforeRuntimeExit.get()).toBeNull();
    await expect(task.persistence.get()).resolves.toBeUndefined();
  });

  it("holds the very promise appended to the chain", () => {
    const task = taskCells();
    const next = task.persistence.get().then(() => undefined);
    task.persistence.set(next);
    expect(task.persistence.get()).toBe(next);
  });
});

describe("agent cells", () => {
  it("starts empty and lets each held owner be taken once", () => {
    const agent = agentCells();
    expect(agent.store.get()).toBeNull();
    for (const slot of [agent.check, agent.session, agent.expiry])
      expect(slot.take()).toBeNull();
    const check = {} as never;
    agent.check.set(check);
    expect(agent.check.take()).toBe(check);
    expect(agent.check.get()).toBeNull();
  });
});

describe("chat task cells", () => {
  it("starts with nothing pending, staging ready and no journal", () => {
    const chatTask = chatTaskCells();
    expect(chatTask.readonlyTask.get()).toBeNull();
    expect(chatTask.attachmentTask.take()).toBeNull();
    expect(chatTask.stagingReady.get()).toBe(true);
    expect(chatTask.journal.get()).toBeNull();
  });
});

describe("connector cells", () => {
  it("starts with no owner or start, checking and not cancelled", () => {
    const connector = connectorCells();
    expect(connector.credentialStore.get()).toBeNull();
    expect(connector.runtime.get()).toBeNull();
    expect(connector.startInFlight.get()).toBeNull();
    expect(connector.startCancellation.get()).toBeNull();
    expect(connector.startupChecking.get()).toBe(true);
    expect(connector.startupResumeCancelled.get()).toBe(false);
  });

  it("hands a later reader the same start and cancellation objects", () => {
    const connector = connectorCells();
    const inFlight = () => connector.startInFlight.get();
    const cancellation = () => connector.startCancellation.get();
    const start = Promise.resolve();
    const abort = new AbortController();
    connector.startInFlight.set(start);
    connector.startCancellation.set(abort);
    expect(inFlight()).toBe(start);
    expect(cancellation()).toBe(abort);
  });
});

describe("authority cells", () => {
  it("starts idle and admits one transition at a time", () => {
    const authority = authorityCells();
    expect(authority.activeKind.get()).toBeNull();
    expect(authority.transitions.current()).toBeNull();
    expect(authority.transitions.tryReserve("connector-start")).toBeTruthy();
    expect(authority.transitions.tryReserve("connector-start")).toBeFalsy();
    expect(authorityCells().transitions.current()).toBeNull();
  });
});
