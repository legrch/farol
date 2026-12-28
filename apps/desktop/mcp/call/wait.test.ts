import { expect, it } from "vitest";
import { waited } from "./wait.ts";

const first = {
  requestId: "first",
  context: { profileId: "profile", backendGeneration: "backend" },
};
const running = {
  status: "ok",
  data: {
    state: "running",
    stdoutOffset: "0",
    stderrOffset: "0",
    stdoutBytes: "0",
    stderrBytes: "0",
  },
};

it("looks again under a new request ID until the command ends", async () => {
  const ids: string[] = [];
  const answer = await waited(
    async (call) => {
      ids.push(call.requestId);
      return ids.length < 2 ? running : { status: "ok" };
    },
    first,
    async () => false,
  );
  expect(answer).toEqual({ status: "ok" });
  expect(ids[0]).toBe("first");
  expect(ids[1]).not.toBe("first");
});

it("looks no more once the wait is over", async () => {
  let looks = 0;
  const answer = await waited(
    async () => {
      looks++;
      return running;
    },
    first,
    async () => true,
  );
  expect(answer).toBe(running);
  expect(looks).toBe(1);
});
