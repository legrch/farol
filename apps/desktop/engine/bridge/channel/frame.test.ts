import { expect, it } from "vitest";
import { Decoder, frame, parseJSON } from "./frame.ts";
import { maxFrameBytes, validate } from "../wire.ts";

it("keeps framed UTF-8 and uint64 strings lossless, and rejects hostile bounds", () => {
  const original = { text: "Лампа 🪔", bytes: "18446744073709551615" };
  const encoded = frame(original);
  const decoder = new Decoder();
  const actual: unknown[] = [];
  for (const byte of encoded)
    decoder.push(Buffer.from([byte]), (v) => actual.push(v));
  decoder.finish();
  expect(actual).toEqual([original]);
  for (const length of [0, maxFrameBytes + 1, 0xffffffff]) {
    const header = Buffer.alloc(4);
    header.writeUInt32BE(length);
    expect(() => new Decoder().push(header, () => {})).toThrow();
  }
  const truncated = new Decoder();
  truncated.push(encoded.subarray(0, -1), () => {});
  expect(() => truncated.finish()).toThrow();
  expect(() => parseJSON('{"id":"a","id":"b"}')).toThrow("duplicate");
  expect(() => parseJSON('{"a":{"x":1,"x":2}}')).toThrow("duplicate");
  expect(validate("json", 9007199254740992)).toBe(false);
  expect(validate("decimal", "18446744073709551616")).toBe(false);
  expect(
    validate("Response", {
      jsonrpc: "2.0",
      id: "r",
      error: { code: 1, message: "x" },
      result: {},
    }),
  ).toBe(false);
});

it("rejects lone surrogates before path decoding while preserving valid pairs and literal escapes", () => {
  for (const raw of [
    String.raw`{"path":"\ud800.md"}`,
    String.raw`{"path":"\udc00.md"}`,
    String.raw`{"path":"\ud800x\udc00"}`,
    String.raw`{"\ud800":"value"}`,
  ])
    expect(() => parseJSON(raw)).toThrow("invalid Unicode");
  for (const raw of [
    String.raw`{"path":"\ud83c\udf0a.md"}`,
    String.raw`{"path":"\ufffd.md"}`,
    String.raw`{"path":"\\ud800.md"}`,
  ])
    expect(() => parseJSON(raw)).not.toThrow();
  expect(validate("json", { path: "\ud800.md" })).toBe(false);
  expect(validate("json", { "\ud800": "value" })).toBe(false);
  expect(validate("json", { path: "🌊.md" })).toBe(true);
});

it("rejects EOF after a complete nonzero frame header", () => {
  const header = Buffer.alloc(4);
  header.writeUInt32BE(3);
  const decoder = new Decoder();
  decoder.push(header, () => {});
  expect(() => decoder.finish()).toThrow();
});
