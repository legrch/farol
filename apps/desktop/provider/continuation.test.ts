import { describe, expect, it } from "vitest";
import { canonicalJson } from "./registry";
import { callDigest, outputOf, replayOf } from "./continuation";
import { currentCallPrefix, digest, turnKey, turnTag } from "./identity";
import { localOwner } from "../../../tests/support/turns";
import { bindingFingerprint, responseRequestSchema } from "./request";

const identity = {
  sessionId: "s",
  threadId: "t",
  turnId: "u",
  rootTurnId: "r",
};
const tag = turnTag(identity);
const callId = `${currentCallPrefix(tag)}${"1".repeat(16)}`;

function request(input: unknown[], model = "m") {
  return responseRequestSchema.parse({
    model,
    stream: true,
    input,
    tools: [],
    client_metadata: {
      session_id: "s",
      thread_id: "t",
      turn_id: "u",
      root_turn_id: "r",
    },
  });
}

const replay = [
  {
    type: "function_call",
    call_id: callId,
    id: "fc_1",
    name: "tool",
    arguments: "{}",
  },
  { type: "function_call_output", call_id: callId, output: "done" },
];

// A turn of the stand-in owner with one pending call, after `before` when given: an
// earlier call that was answered with it.
async function turn(before?: Readonly<{ id: string; output: string }>) {
  const owner = localOwner({
    journal: {
      admit: async () => "admitted",
      release: async () => undefined,
    },
  });
  const receipt = await owner.receive({
    thread: identity.threadId,
    identity: turnKey(identity),
    key: digest(turnKey(identity)),
    binding: bindingFingerprint(request([])),
    mentions: [],
  });
  if (receipt.kind !== "new") throw new Error("FIXTURE_NOT_RECEIVED");
  await owner.admit(receipt.turn, "0".repeat(64));
  const issue = (id: string) =>
    owner.call(receipt.turn, {
      entropy: id.slice(-16),
      digest: callDigest("fc_1", "tool", "{}", null),
    });
  const output = (data: ReturnType<typeof request>) =>
    owner.output(receipt.turn, replayOf(data, tag));
  if (before) {
    await issue(before.id);
    await output(
      request([
        { ...replay[0], call_id: before.id },
        { ...replay[1], call_id: before.id, output: before.output },
      ]),
    );
  }
  await issue(callId);
  return output;
}

async function code(
  input: unknown[],
  model = "m",
  before?: Readonly<{ id: string; output: string }>,
) {
  const reply = await (await turn(before))(request(input, model));
  return reply.kind === "refused" ? reply.reason : "none";
}

describe("provider continuation", () => {
  it("returns the pending call's output and its canonical form", async () => {
    const data = request(replay);
    await expect((await turn())(data)).resolves.toEqual({
      kind: "accepted",
      callId,
      verdict: null,
    });
    expect(outputOf(data, callId)).toBe("done");
    expect(replayOf(data, tag).outputs).toEqual([
      { id: callId, digest: digest(canonicalJson("done")) },
    ]);
  });

  it("refuses a different model binding", async () => {
    await expect(code(replay, "n")).resolves.toBe(
      "FAROL_CONTINUATION_BINDING_INVALID",
    );
  });

  it("refuses a missing output or a duplicated call", async () => {
    await expect(code(replay.slice(0, 1))).resolves.toBe(
      "FAROL_CONTINUATION_CARDINALITY_INVALID",
    );
    await expect(code([...replay, replay[0]])).resolves.toBe(
      "FAROL_CONTINUATION_CARDINALITY_INVALID",
    );
  });

  it("refuses a call that differs from the one issued", async () => {
    for (const changed of [
      { name: "other" },
      { id: "fc_2" },
      { arguments: "{ }" },
      { namespace: "other" },
      { namespace: 5 },
    ]) {
      await expect(
        code([{ ...replay[0], ...changed }, replay[1]]),
      ).resolves.toBe("FAROL_CONTINUATION_CALL_INVALID");
    }
  });

  it("refuses an output that is not bounded text", async () => {
    await expect(code([replay[0], { ...replay[1], output: 5 }])).resolves.toBe(
      "FAROL_CONTINUATION_OUTPUT_INVALID",
    );
  });

  it("refuses a replay whose earlier output changed", async () => {
    const before = {
      id: `${currentCallPrefix(tag)}${"2".repeat(16)}`,
      output: "before",
    };
    const input = [
      { ...replay[0], call_id: before.id },
      { ...replay[1], call_id: before.id, output: "after" },
      ...replay,
    ];
    await expect(code(input, "m", before)).resolves.toBe(
      "FAROL_CONTINUATION_REPLAY_INVALID",
    );
  });
});
