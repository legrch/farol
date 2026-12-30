import { expect, it } from "vitest";
import { explainAnswer } from "./partial.ts";

// The edges of a command's window and the words after a refusal; the tools over
// stdio are in tests/integration/computer/tool-faults.test.ts.
function read(
  bytes: readonly number[],
  at: {
    offset?: number;
    total?: number;
    state?: string;
    rootState?: string;
  } = {},
) {
  const { offset = 0, state = "terminal", rootState = "exited" } = at;
  const total = at.total ?? offset + bytes.length;
  const data = {
    state,
    rootState,
    stdoutBase64: Buffer.from(bytes).toString("base64"),
    stdoutOffset: String(offset),
    stdoutNext: String(offset + bytes.length),
    stdoutBytes: String(total),
    stderrBase64: "",
    stderrOffset: "0",
    stderrNext: "0",
    stderrBytes: "0",
  };
  const answer: { status: string; data: object; message?: string } = {
    status: "ok",
    data,
  };
  return explainAnswer("computer_shell_read", answer);
}
const shown = (...args: Parameters<typeof read>) => read(...args).data;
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

it("cuts a window of bytes at a character's edge too", () => {
  expect(shown([0, 97, ...face.slice(0, 2)], { total: 100 })).toMatchObject({
    stdoutBase64: Buffer.from([0, 97]).toString("base64"),
    stdoutNext: "2",
  });
});

it("counts what an offset starts with that only continues a character", () => {
  const answer = read([...face.slice(2), 97], { offset: 4 });
  expect(answer.data).toMatchObject({ stdout: "a", stdoutNext: "7" });
  expect(answer.message).toContain("stdout starts with 2 bytes (0x80 to 0xBF)");
});

it("says that a command whose cleanup is unconfirmed has ended", () => {
  const said = read([], { state: "unknown" }).message;
  expect(said).toContain("The command ended");
  expect(said).not.toContain("may still be running");
});

it("takes an unconfirmed command whose root still runs as unfinished", () => {
  const answer = read([97, ...face.slice(0, 2)], {
    state: "unknown",
    rootState: "running",
  });
  expect(answer.data).toMatchObject({ stdout: "a", stdoutNext: "1" });
  expect(answer.message).toContain("it may still be running");
});

it("leaves an answer that already says what happened", () => {
  const answer = { status: "refused", code: "X", message: "said" };
  expect(explainAnswer("computer_workspace_edit", answer)).toBe(answer);
});

const said = (
  tool: string,
  code: string,
  {
    write = false,
    resent = false,
    data,
  }: { write?: boolean; resent?: boolean; data?: object } = {},
) => {
  const answer: {
    status: string;
    code: string;
    data?: object;
    message?: string;
  } = { status: "refused", code, ...(data ? { data } : {}) };
  return explainAnswer(tool, answer, { write, resent }).message;
};
const changes = ["write", "edit", "remove"].map(
  (kind) => `computer_workspace_${kind}`,
);
// A repeat of an operation that ran before can be refused too, at a Stop's
// fence or ahead of the check that knows it: only then does a refusal speak of
// anything but its own call.
const unchanged = "This call changed nothing.";
const unstarted = "This call started nothing.";
const another = "A new attempt needs a new operationId.";

it.each([false, true])(
  "says of a refused start with write=%s only what this call did",
  (write) => {
    const text = said("computer_shell_start", "PROCESS_UNAVAILABLE", { write });
    expect(text).toContain(unstarted);
    expect(text).toContain(another);
    expect(text).not.toContain("earlier");
    expect(
      said("computer_shell_start", "PROCESS_UNAVAILABLE", {
        write,
        resent: true,
      }),
    ).toContain(
      `${unstarted} An earlier call with this operationId may have run the command: read it with computer_shell_read by its handle.`,
    );
  },
);

it.each(changes)(
  "says of a refused %s only what this call did, and asks a new operationId",
  (tool) => {
    for (const code of [
      "WORKSPACE_EDIT_NO_MATCH",
      "WORKSPACE_EDIT_NOT_UNIQUE",
      "WORKSPACE_EDIT_OVERLAP",
      "WORKSPACE_MUTATION_CONFLICT",
      "WORKSPACE_NOT_FOUND",
      "AUTHORITY_EXPIRED",
    ]) {
      const text = said(tool, code);
      expect(text).toContain(unchanged);
      expect(text).toContain(another);
      expect(text).not.toContain("earlier");
      expect(said(tool, code, { resent: true })).toContain(
        `${unchanged} An earlier call with this operationId may have made the change: read it with computer_mutation_read.`,
      );
    }
    expect(said(tool, "WORKSPACE_MUTATION_CONFLICT")).toContain(
      "The file already exists or is not what expectedSha256 says.",
    );
  },
);

it.each(["write", "edit", "remove"])(
  "points a %s refused for a used operationId at its record",
  (kind) => {
    expect(
      said(
        `computer_workspace_${kind}`,
        "COMPUTER_MUTATION_OPERATION_CONFLICT",
      ),
    ).toBe(
      "This operationId was used before. Read what that did with computer_mutation_read before you change anything.",
    );
  },
);

const stopped =
  "Farol is stopping this connection, for a Stop, a change of access or a quit. After a change of folders or access it connects again by itself once the folders pass their check, so wait a moment before the next call. If calls still fail, ask the owner to connect this Mac in Setup → Connect this Mac.";

it.each([...changes, "computer_shell_start"])(
  "says that Farol is stopping where a Stop refused %s",
  (tool) => {
    const text = said(tool, "COMPUTER_MCP_STOPPING", { write: true });
    expect(text).toBe(
      `${stopped} ${tool === "computer_shell_start" ? unstarted : unchanged}`,
    );
  },
);

it("says only that Farol is stopping where a Stop refused a read", () => {
  expect(said("computer_workspace_search", "COMPUTER_MCP_STOPPING")).toBe(
    stopped,
  );
});

// What Go answers to write=true in a Read only workspace.
it.each(["AUTHORITY_PATH_DENIED", "AUTHORITY_MUTATION_OWNERSHIP_DENIED"])(
  "gives the Read only advice for a write=true start refused with %s",
  (code) => {
    expect(said("computer_shell_start", code, { write: true })).toContain(
      "If the workspace is Read only, use write=false, or ask the owner to set its Access to Read & write in Setup → Workspaces.",
    );
    expect(said("computer_shell_start", code)).not.toContain("Read only");
  },
);

it.each([
  "PROCESS_NATIVE_REFUSED",
  "PROCESS_UNAVAILABLE",
  "AUTHORITY_EXPIRED",
  "AUTHORITY_CAPABILITY_DENIED",
])("gives no Read only advice for a start refused with %s", (code) => {
  expect(said("computer_shell_start", code, { write: true })).not.toMatch(
    /Read only|write=false/,
  );
});

it("says that a change read back as refused was not made", () => {
  const code = "WORKSPACE_EDIT_NO_MATCH";
  expect(said("computer_mutation_read", code, { data: {} })).toMatch(
    /^That change was not made\. An oldText .* A new attempt needs a new operationId\.$/,
  );
  // Without a record the refusal is of the read itself.
  expect(said("computer_mutation_read", code)).toMatch(
    /^This says nothing about whether that change was made\./,
  );
});

it.each([{ observed: false }, { result: { observed: false } }])(
  "says that a task's state is the stored one, not one seen now: %j",
  (data) => {
    const answer = { status: "ok", data };
    expect(explainAnswer("coding_task_status", answer)).toHaveProperty(
      "message",
      "This is the state Farol stored last, not one seen just now.",
    );
  },
);

it("adds nothing to a task's state seen now", () => {
  const answer = { status: "ok", data: { observed: true } };
  expect(explainAnswer("coding_task_status", answer)).not.toHaveProperty(
    "message",
  );
});

const none = {
  links: 0,
  hardLinks: 0,
  special: 0,
  unnamed: 0,
  tooLarge: 0,
  notText: 0,
  stoppedEarly: false,
};
const noted = (tool: string, data: object) => {
  const answer: { status: string; data: object; message?: string } = {
    status: "ok",
    data,
  };
  return explainAnswer(tool, answer).message;
};

it.each([
  [
    { links: 3, special: 1 },
    false,
    "3 links and 1 special file are not shown.",
  ],
  [{ links: 1 }, false, "1 link is not shown."],
  [{ hardLinks: 2 }, false, "2 hard-linked files are not shown."],
  [
    { links: 1, hardLinks: 1, unnamed: 2 },
    false,
    "1 link, 1 hard-linked file and 2 entries with names Farol does not take are not shown.",
  ],
  [{ links: 2 }, true, "At least 2 links are not shown."],
])("counts what a listing leaves out: %j", (counts, truncated, said) => {
  const message = noted("computer_workspace_list", {
    entries: [],
    truncated,
    unshown: { ...none, ...counts },
  });
  expect(message).toContain(said);
  expect(message?.includes("Partial:") ?? false).toBe(truncated);
});

const searched = (counts: object, limits: object = {}) =>
  noted("computer_workspace_search", {
    matches: [],
    resultLimited: false,
    scanLimited: false,
    ...limits,
    unshown: { ...none, ...counts },
  });

it("counts what a search passed over", () => {
  expect(searched({ notText: 1, links: 2 })).toContain(
    "Not searched: 2 links and 1 file that is not UTF-8 text.",
  );
  const stopped = searched({ stoppedEarly: true }, { scanLimited: true });
  expect(stopped).toContain("stopped at its time or size limit");
  expect(stopped).not.toContain("Not searched:");
});

it.each([
  // An entry, directory, depth or ignore-rule limit says no more than this.
  ["a bound of the walk", {}, { scanLimited: true }],
  ["time or bytes", { stoppedEarly: true }, { scanLimited: true }],
  ["a full result", {}, { resultLimited: true }],
])("does not count a total where the walk met %s", (_, counts, limits) => {
  expect(searched({ ...counts, tooLarge: 2 }, limits)).toContain(
    "Not searched: at least 2 files over 8 MiB.",
  );
});

it.each([
  ["computer_shell_start", {}, "computer_shell_read by this operationId"],
  [
    "computer_shell_cancel",
    { status: "requested" },
    "does not show that the command ended",
  ],
  [
    "computer_shell_cancel",
    { status: "already_terminal" },
    "had already ended, so nothing was cancelled",
  ],
  ["computer_workspace_bootstrap", { complete: false }, "not all instructions"],
  ["coding_task_list", { rows: [], next: "n" }, "pass next as cursor"],
  ["coding_task_stop", { ended: false }, "requested, not confirmed"],
  ["coding_task_status", { resultUnavailable: {} }, "result text was not read"],
  [
    "coding_task_operation_read",
    { receipt: { state: "outcome_unknown" } },
    "do not send it again",
  ],
])("says where an ok answer of %s stops short", (tool, data, note) => {
  const answer: { status: string; data: object; message?: string } = {
    status: "ok",
    data,
  };
  expect(explainAnswer(tool, answer).message).toContain(note);
});

it.each([
  ["computer_workspace_bootstrap", { complete: true }],
  ["coding_task_list", { rows: [] }],
  ["coding_task_stop", { ended: true }],
  ["coding_task_status", { observed: true }],
])("adds nothing to a whole answer of %s", (tool, data) => {
  expect(explainAnswer(tool, { status: "ok", data })).not.toHaveProperty(
    "message",
  );
});

it("says that Farol ended what a command left running", () => {
  const data = {
    state: "exited",
    rootState: "exited",
    stdoutBase64: "",
    stdoutOffset: "0",
    stdoutNext: "0",
    stdoutBytes: "0",
    stderrBase64: "",
    stderrOffset: "0",
    stderrNext: "0",
    stderrBytes: "0",
  };
  const message = (more: object) =>
    (
      explainAnswer("computer_shell_read", {
        status: "ok",
        data: { ...data, ...more },
      }) as { message?: string }
    ).message;
  expect(message({ endedLeftRunning: true })).toContain("Farol ended them");
  expect(message({})).toBeUndefined();
});

it.each([
  "fatal: gitfile does not point to a valid repository: /w/tree/.git\n",
  "warning: x\nfatal: not a git repository: /elsewhere/.git/worktrees/tree\n",
])("says why Git may not open a repository named by a .git file", (said) => {
  const answer = read([...Buffer.from(said)]);
  expect(answer.message).toContain("the .git file is not broken");
});

it.each([
  "fatal: not a git repository (or any of the parent directories): .git\n",
  "fatal: not a git repository: '.git'\n",
  "fatal: not a git repository: '/w/elsewhere'\n",
])("says nothing of a .git file where Git was not sent by one", (said) => {
  expect(read([...Buffer.from(said)]).message).toBeUndefined();
});

it("keeps launch advice out of other answers and preserves unknown outcomes", () => {
  const ok = { status: "ok", data: {} };
  const reason = { shellRefusal: "directory_policy" as const };
  expect(explainAnswer("computer_workspace_catalogue", ok)).toEqual(ok);
  expect(explainAnswer("computer_workspace_list", ok, reason)).toEqual(ok);
  expect(explainAnswer("computer_connection_status", ok, reason)).toMatchObject(
    { message: expect.stringContaining("folder where it is installed") },
  );
  const unknown = { status: "unknown", code: "timeout" };
  expect(explainAnswer("computer_connection_status", unknown, reason)).toEqual(
    explainAnswer("computer_connection_status", unknown),
  );
});
