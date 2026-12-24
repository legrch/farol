import { expect, it } from "vitest";
import { explainAnswer } from "./partial.ts";

// The edges of a command's window; the tools over stdio are in
// tests/integration/computer/tool-faults.test.ts.
function shown(
  bytes: readonly number[],
  at: { offset?: number; total?: number; state?: string } = {},
) {
  const { offset = 0, state = "terminal" } = at;
  const total = at.total ?? offset + bytes.length;
  const data = {
    state,
    stdoutBase64: Buffer.from(bytes).toString("base64"),
    stdoutOffset: String(offset),
    stdoutNext: String(offset + bytes.length),
    stdoutBytes: String(total),
    stderrBase64: "",
    stderrOffset: "0",
    stderrNext: "0",
    stderrBytes: "0",
  };
  return explainAnswer("computer_shell_read", { status: "ok", data }).data!;
}
const face = [...Buffer.from("🙂")];

it.each([1, 2, 3])(
  "keeps %s bytes of a cut character for the next read",
  (held) => {
    expect(shown([97, ...face.slice(0, held)], { total: 100 })).toMatchObject({
      stdout: "a",
      stdoutNext: "1",
    });
  },
);

it("gives nothing yet where a running command has written part of one character", () => {
  expect(
    shown(face.slice(0, 2), { offset: 5, state: "running" }),
  ).toMatchObject({ stdout: "", stdoutNext: "5" });
});

it("takes a stream that starts inside a character for bytes, not text", () => {
  expect(shown(face.slice(1))).toHaveProperty("stdoutBase64");
});

it("leaves an answer that already says what happened", () => {
  const answer = { status: "refused", code: "X", message: "said" };
  expect(explainAnswer("computer_workspace_edit", answer)).toBe(answer);
});

// The engine refuses some calls ahead of its check for a repeated operation
// ID, so a refusal speaks of its own call only.
it.each([false, true])(
  "says of a refused start with write=%s only what this call did",
  (write) => {
    const answer = { status: "refused", code: "PROCESS_UNAVAILABLE" };
    expect(explainAnswer("computer_shell_start", answer, write)).toHaveProperty(
      "message",
      expect.stringMatching(
        /^This call ran nothing\. An earlier one with the same operationId may have run\./,
      ),
    );
  },
);

it.each(["write", "edit", "remove"])(
  "points a %s refused for a used operationId at its record",
  (kind) => {
    const code = "COMPUTER_MUTATION_OPERATION_CONFLICT";
    expect(
      explainAnswer(`computer_workspace_${kind}`, { status: "refused", code }),
    ).toHaveProperty(
      "message",
      "This operationId was used before. Read what that did with computer_mutation_read before you change anything.",
    );
  },
);
