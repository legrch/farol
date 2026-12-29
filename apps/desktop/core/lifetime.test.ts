import { expect, it, vi } from "vitest";
import type { Client } from "../bridge/client.ts";
import { CoreLifetime } from "./lifetime.ts";

it("keeps the first abort and reports the first cleanup failure after joining every stop", async () => {
  const events: string[] = [];
  const failure = new Error("settings stop");
  const client = {
    close: async () => {
      events.push("close");
      throw new Error("later pipe failure");
    },
  } as unknown as Client;
  const bridges = {
    updates: { cut: () => events.push("cut"), end: vi.fn(async () => {}) },
    documents: {
      state: "stopped" as const,
      stop: async () => {
        events.push("documents");
        throw failure;
      },
    },
    connection: {
      unfollow: async () => {
        events.push("connection");
      },
    },
  };
  const lifetime = new CoreLifetime(client, bridges, undefined, false);
  const abort = lifetime.abortStartup();
  expect(lifetime.close()).toBe(abort);
  await expect(abort).rejects.toBe(failure);
  expect(events).toEqual(["cut", "documents", "connection", "close"]);
});
