import { describe, expect, it } from "vitest";
import {
  expiresAlone,
  expiresByItself,
  laneOf,
  reservedRequestId,
  validCallBody,
  validCallDeadline,
  wireRequestId,
} from "./lane.ts";
import type { Json } from "./wire.ts";

describe("laneOf", () => {
  it("names the three read lanes and nothing else", () => {
    expect(laneOf("chat.browser.next")).toBe("browser");
    expect(laneOf("computer.settings.document.next")).toBe("settings");
    expect(laneOf("computer.connector.health")).toBe("health");
    expect(laneOf("computer.connector.polling")).toBeUndefined();
    expect(laneOf("core.status")).toBeUndefined();
  });
});

describe("expiresAlone", () => {
  it("lets a lost read of what stays readable end alone", () => {
    for (const method of [
      "core.status",
      "core.fresh.status",
      "chat.operation.read",
      "computer.check.observe",
      "task.registry.read",
    ])
      expect(expiresAlone(method), method).toBe(true);
  });

  it("keeps a lost effect, a lost hand-over and an unknown method fatal", () => {
    for (const method of [
      "core.fresh.close",
      "task.registry.edit",
      "chat.browser.next",
      "computer.settings.document.next",
      "release.update.next",
      "release.update.status",
      "computer.connector.verification",
      "computer.tunnel.probe",
      "operation.log.append",
      "computer.connector.polling",
      "no.such.method",
    ])
      expect(expiresAlone(method), method).toBe(false);
  });
});

describe("expiresByItself", () => {
  it("names the lanes and the polling diagnostic alone", () => {
    for (const method of [
      "chat.browser.next",
      "computer.settings.document.next",
      "computer.connector.health",
      "computer.connector.polling",
    ])
      expect(expiresByItself(method), method).toBe(true);
    for (const method of ["core.status", "task.registry.edit"])
      expect(expiresByItself(method), method).toBe(false);
  });
});

describe("wire request identifiers", () => {
  it("reserves both sequenced namespaces", () => {
    expect(reservedRequestId("desktop-call:abc:1")).toBe(true);
    expect(reservedRequestId("desktop-poll-browser:abc:1")).toBe(true);
    expect(reservedRequestId("caller-1")).toBe(false);
  });

  it("builds a call or lane identifier from the nonce and sequence", () => {
    expect(wireRequestId(undefined, "nonce", 7n)).toBe("desktop-call:nonce:7");
    expect(wireRequestId("browser", "nonce", 7n)).toBe(
      "desktop-poll-browser:nonce:7",
    );
    expect(wireRequestId("health", "nonce", 18446744073709551615n)).toBe(
      "desktop-poll-health:nonce:18446744073709551615",
    );
  });

  it("builds identifiers that callers cannot submit", () => {
    for (const lane of [undefined, "browser", "settings", "health"] as const)
      expect(reservedRequestId(wireRequestId(lane, "n", 1n))).toBe(true);
  });
});

describe("validCallDeadline", () => {
  it.each(["task.context.recover", "task.context.delete"])(
    "lets %s wait longer than Go waits for the fence",
    (method) => {
      expect(validCallDeadline(75_000, undefined, method)).toBe(true);
      expect(validCallDeadline(75_001, undefined, method)).toBe(false);
      expect(validCallDeadline(75_000, undefined, "task.registry.read")).toBe(
        false,
      );
    },
  );

  it("lets a change that has a Codex checked wait as long, and no other", () => {
    const method = "computer.authority.change";
    const asks = (timeoutMs: number, body: Json, name = method) =>
      validCallDeadline(timeoutMs, undefined, name, body);
    const codex = { command: "{}", codex: {} };
    expect(asks(75_000, codex)).toBe(true);
    expect(asks(75_001, codex)).toBe(false);
    expect(asks(75_000, codex, "computer.authority.hold")).toBe(false);
    for (const body of [
      { command: "{}", change: {} },
      ["codex"],
      "codex",
      null,
    ])
      expect(asks(30_001, body)).toBe(false);
    expect(asks(30_000, { command: "{}" })).toBe(true);
  });

  it("lets Go wait for the proof of a check as long, and no other custody call", () => {
    const method = "computer.custody.confirm";
    expect(validCallDeadline(75_000, undefined, method)).toBe(true);
    expect(validCallDeadline(75_001, undefined, method)).toBe(false);
    for (const other of ["attach", "claim", "clear", "begin", "configure"])
      expect(
        validCallDeadline(30_001, undefined, `computer.custody.${other}`),
      ).toBe(false);
  });

  it("accepts a positive budget up to thirty seconds", () => {
    expect(validCallDeadline(1, undefined)).toBe(true);
    expect(validCallDeadline(30000, undefined)).toBe(true);
    expect(validCallDeadline(2000, Date.now())).toBe(true);
  });

  it("refuses any other budget or a non-integer host deadline", () => {
    for (const timeoutMs of [0, -1, 30001, Number.NaN, Infinity])
      expect(validCallDeadline(timeoutMs, undefined)).toBe(false);
    for (const deadline of [1.5, Number.NaN, 2 ** 53, Infinity])
      expect(validCallDeadline(2000, deadline)).toBe(false);
  });
});

describe("validCallBody", () => {
  const ordinary = {
    id: "call-1",
    body: { anything: true },
    operationId: undefined,
    lane: undefined,
    polling: false,
  };

  it("leaves an ordinary call body to its module", () => {
    expect(validCallBody(ordinary)).toBe(true);
    expect(validCallBody({ ...ordinary, operationId: "operation-1" })).toBe(
      true,
    );
  });

  it("refuses an identifier outside the id grammar", () => {
    expect(validCallBody({ ...ordinary, id: "bad id!" })).toBe(false);
    expect(validCallBody({ ...ordinary, id: "" })).toBe(false);
  });

  it("requires the exact body of a read lane and no operation fence", () => {
    const lane = { ...ordinary, lane: "browser" as const };
    expect(validCallBody({ ...lane, body: { deadlineMillis: "100" } })).toBe(
      true,
    );
    expect(validCallBody({ ...lane, body: {} })).toBe(false);
    expect(
      validCallBody({
        ...lane,
        body: { deadlineMillis: "100" },
        operationId: "operation-1",
      }),
    ).toBe(false);
    expect(
      validCallBody({
        ...ordinary,
        lane: "settings",
        body: { after: "0", deadlineMillis: "100" },
      }),
    ).toBe(true);
    expect(
      validCallBody({
        ...ordinary,
        lane: "health",
        body: {
          binding: {
            buildId: "build",
            profileId: "profile",
            backendGeneration: "backend",
            runtimeId: "runtime",
            connectorGeneration: "1",
          },
          expectedInstanceId: "instance",
        },
      }),
    ).toBe(true);
    expect(
      validCallBody({
        ...ordinary,
        lane: "health",
        body: { deadlineMillis: "1" },
      }),
    ).toBe(false);
  });

  it("requires a polling request body and no operation fence", () => {
    const polling = { ...ordinary, polling: true };
    const body = {
      binding: {
        buildId: "build",
        profileId: "profile",
        backendGeneration: "backend",
        runtimeId: "runtime",
        connectorGeneration: "1",
      },
      samples: { cycles: "10", errors: "0" },
    };
    expect(validCallBody({ ...polling, body })).toBe(true);
    expect(validCallBody({ ...polling, body: {} })).toBe(false);
    expect(
      validCallBody({ ...polling, body, operationId: "operation-1" }),
    ).toBe(false);
  });
});
