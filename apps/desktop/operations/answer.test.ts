import { expect, it } from "vitest";
import { closedAnswer, closedWord } from "./answer";

it("keeps the words the log owner reads and no other text", () => {
  for (const word of ["", "done", "OPERATION_REFUSED", "ENOENT", "terminal"])
    expect(closedWord(word)).toBe(word);
  for (const value of ["a private message", "/Users/private", 7, null, {}])
    expect(closedWord(value)).toBe("?");
});

it("holds only the fields the rules read, in closed words", () => {
  expect(
    closedAnswer({
      ok: false,
      code: "PRIVATE_CODE",
      message: "PRIVATE",
      error: { code: "OPERATION_REFUSED", message: "PRIVATE" },
      data: { state: "running", stdoutBase64: "PRIVATE", rootWaited: "yes" },
    }),
  ).toEqual({
    ok: false,
    code: "?",
    error: { code: "OPERATION_REFUSED" },
    data: { state: "running", rootWaited: false },
  });
  for (const value of [null, false]) expect(closedAnswer(value)).toBe(value);
  for (const value of [undefined, true, 3, "PRIVATE", []])
    expect(closedAnswer(value)).toEqual({});
});

it.each([
  "ENOENT",
  "EACCES",
  "EPERM",
  "ECONNREFUSED",
  "ECONNRESET",
  "EPIPE",
  "ETIMEDOUT",
  "ABORT_ERR",
])("hands over the errno %s as it is, and nothing of its error", (errno) => {
  const error = Object.assign(new Error("PRIVATE"), { code: errno });
  expect(closedAnswer({ ok: false, error })).toEqual({
    ok: false,
    error: { code: errno },
  });
});

it("hands over an AbortError by its name, without its message", () => {
  const abort = Object.assign(new Error("PRIVATE"), { name: "AbortError" });
  expect(closedAnswer({ ok: false, error: abort })).toEqual({
    ok: false,
    error: { name: "AbortError" },
  });
});

it("says of a rejection which classifying fields it has, never its message", () => {
  expect(closedAnswer(new Error("PRIVATE"), true)).toEqual({});
  expect(
    closedAnswer(
      Object.assign(new Error("PRIVATE"), { code: undefined }),
      true,
    ),
  ).toEqual({ code: null });
});
