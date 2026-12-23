import { describe, expect, it, vi } from "vitest";
import type { AuthorityLink } from "../bridge/authority";
import type { ProductConfigurationCommand } from "../../../src/pkg/product-settings/contract";
import { createDesktopAuthority } from "./authority";
import { createCell } from "./cell";
import { AuthorityTransitionReservation } from "./transition";

const rename = {
  kind: "computer.rename",
  name: "a",
} as ProductConfigurationCommand;
const effect = { change: { kind: "rename", now: "n", input: "{}" } };

function harness(answer: object = { status: "done", answer: {} }) {
  const order: string[] = [];
  const state = { told: true, agent: false, connectorTask: false };
  const ask = vi.fn(async (method: string) => {
    order.push(method);
    return answer;
  });
  const transitions = new AuthorityTransitionReservation();
  const activeKind = createCell<ProductConfigurationCommand["kind"] | null>(
    null,
  );
  const warn = vi.fn();
  const authority = createDesktopAuthority({
    link: () => ({ ask }) as unknown as AuthorityLink,
    facts: {
      changed: async () => {
        order.push("facts");
        return state.told;
      },
      again: async () => {
        order.push("again");
        return true;
      },
    },
    activeKind,
    agentRunning: () => state.agent,
    transitions,
    connectorTask: () => state.connectorTask,
    warn,
  });
  return { authority, ask, order, state, transitions, activeKind, warn };
}

describe("the desktop's change of the authority", () => {
  it("is asked once, after Go holds the facts, under its own command", async () => {
    const h = harness();
    const seen: unknown[] = [];
    h.ask.mockImplementation(async (method: string) => {
      h.order.push(method);
      seen.push(h.activeKind.get(), h.transitions.current());
      return { status: "done", answer: {} };
    });
    await expect(h.authority.change(rename, effect)).resolves.toMatchObject({
      status: "done",
    });
    expect(h.order).toEqual(["facts", "computer.authority.change"]);
    expect(h.ask.mock.calls[0]?.slice(0, 2)).toEqual([
      "computer.authority.change",
      { command: JSON.stringify(rename), ...effect },
    ]);
    expect(seen).toEqual(["computer.rename", "authority-change"]);
    expect(h.activeKind.get()).toBeNull();
    expect(h.transitions.current()).toBeNull();
  });

  it("asks nothing over facts Go does not hold", async () => {
    const h = harness();
    h.state.told = false;
    await expect(h.authority.change(rename, effect)).resolves.toEqual({
      status: "refused",
      code: "SETTINGS_UNAVAILABLE",
    });
    await expect(h.authority.hold("agent")).resolves.toMatchObject({
      held: false,
      status: "refused",
    });
    expect(h.ask).not.toHaveBeenCalled();
    expect(h.transitions.current()).toBeNull();
  });

  it("is refused at once under another transition or a connector task", async () => {
    const h = harness();
    const start = h.transitions.tryReserve("connector-start")!;
    await expect(h.authority.change(rename, effect)).resolves.toEqual({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(JSON.parse(h.warn.mock.calls[0]![1])).toEqual({
      requested: "computer.rename",
      heldBy: "connector-start",
      activeCommand: null,
    });
    start.release();
    h.state.connectorTask = true;
    await expect(h.authority.change(rename, effect)).resolves.toEqual({
      status: "refused",
      code: "CONNECTOR_STOP_REQUIRED",
    });
    expect(h.ask).not.toHaveBeenCalled();
    expect(h.transitions.current()).toBeNull();
  });

  it("frees its reservation when the call throws", async () => {
    const h = harness();
    h.ask.mockRejectedValue(new Error("x"));
    await expect(h.authority.change(rename, effect)).rejects.toThrow("x");
    expect(h.activeKind.get()).toBeNull();
    expect(h.transitions.current()).toBeNull();
  });
});

describe("the desktop's hold of the authority", () => {
  const granted = { status: "done", answer: { id: "hold-1" } };

  it("excludes the desktop's own start until the release was answered", async () => {
    const h = harness(granted);
    const held = await h.authority.hold("agent");
    if (!held.held) throw new Error("not held");
    expect(h.transitions.tryReserve("connector-start")).toBeNull();
    h.state.agent = true;
    await Promise.all([held.release(), held.release()]);
    expect(h.order).toEqual([
      "facts",
      "computer.authority.hold",
      "computer.authority.release",
      "again",
    ]);
    expect(h.ask.mock.calls[1]?.slice(0, 2)).toEqual([
      "computer.authority.release",
      { id: "hold-1", agentRunning: true },
    ]);
    expect(h.transitions.current()).toBeNull();
  });

  it("of a check takes no reservation of the desktop's", async () => {
    const h = harness(granted);
    await h.authority.hold("check");
    expect(h.transitions.current()).toBeNull();
  });

  it("leaves nothing held where Go refused, and says who holds it", async () => {
    const h = harness({
      status: "refused",
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
      answer: { heldBy: "authority-change", running: "computer.rename" },
    });
    await expect(h.authority.hold("scan")).resolves.toMatchObject({
      held: false,
      code: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(h.transitions.current()).toBeNull();
    expect(JSON.parse(h.warn.mock.calls[0]![1])).toEqual({
      requested: "scan",
      heldBy: "authority-change",
      activeCommand: "computer.rename",
    });
  });
});
