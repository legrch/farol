// How JavaScript reads, spells and digests the JSON of context records,
// computed here and replayed by modules/chat/domain/session and
// modules/chat/infra/repos/session. `vitest -u` rewrites the rows.
import { describe, expect, it } from "vitest";
import { digest } from "../../src/modules/chat/infra/repo/layout";

const documents = [
  '""',
  '"plain"',
  '"é ü 漢 😀 𝔽"',
  '"\\u00e9\\u6f22\\ud83d\\ude00"',
  '"q \\" b \\\\ s \\/ \\b \\f \\n \\r \\t"',
  '"\\u0000\\u0001\\u000b\\u001f\\u007f\\u0080\\u009f"',
  '"</script><&> \\u2028\\u2029 \u2028\u2029 \ufeff \\ufffd"',
  '"\\ud800"',
  '"\\udfff x \\udbff\\ud800 \\udc00\\ud800"',
  '"\\ud800\\u0041\\ud800\\n\\ud83dx"',
  '{"\\ud800":"\\udc00"}',
  "[0,-0,0.0,-0.0,1,-1,1.5,100,1e2,1E+2,10e-1]",
  "[0.1,0.2,0.30000000000000004,3.141592653589793,-2.5e-3]",
  "[1e20,1e21,-1e21,1.2345e22,100000000000000000000,1000000000000000000000]",
  "[1e-6,1e-7,0.0000012,0.00000012,-1.5e-7,123e-20]",
  "[9007199254740991,9007199254740992,9007199254740993,12345678901234567890]",
  "[1.7976931348623157e308,1e400,-1e400,5e-324,1e-400,2.2250738585072014e-308]",
  "[4294967295,4294967296,0.1e1,6.02e23,1.0000000000000002]",
  '[true,false,null,[],{},[[[]]],{"a":{}}]',
  ' \t\r\n{ "b" : 1 , "a" : [ 1 , 2 ] } \n',
  '{"b":1,"a":2,"b":3}',
  '{"b":1,"10":2,"2":3,"a":4,"0":5,"01":6,"-1":7,"1.0":8," 1":9}',
  '{"4294967295":1,"4294967294":2,"x":3,"4294967296":4,"9":5}',
  '{"__proto__":{"b":2},"constructor":1,"toString":2,"":3}',
  '{"a":{"2":1,"1":{"z":1,"y":2}},"c":[{"3":1,"k":2}]}',
];
// Bytes that are not UTF-8 become replacement characters before the parse.
const bytes = [
  [0x22, 0xff, 0x22],
  [0x22, 0xc3, 0x22],
  [0x22, 0xc0, 0xaf, 0x22],
  [0x22, 0xe2, 0x80, 0x22],
  [0x22, 0xe0, 0x80, 0x41, 0x22],
  [0x22, 0xed, 0xa0, 0x80, 0x22],
  [0x22, 0xf0, 0x9f, 0x98, 0x22],
  [0x22, 0xf4, 0x90, 0x80, 0x80, 0x22],
  [0x22, 0x80, 0xbf, 0x22],
];
const broken = [
  "",
  "{",
  "[1,]",
  '{"a":1,}',
  "'a'",
  "01",
  "1.",
  ".5",
  "+1",
  "NaN",
  "Infinity",
  "undefined",
  '"\u0001"',
  '"\\x41"',
  '"\\u12"',
  "{} {}",
  "\ufeff{}",
  "\u00a0{}",
  '{"a" 1}',
];

function spelled(text: string) {
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return { refused: true };
  }
  return { json: JSON.stringify(value), digest: digest(value) };
}

function lines(document: Record<string, unknown[]>): string {
  const sections = Object.entries(document).map(
    ([name, value]) =>
      `${JSON.stringify(name)}: [\n${value.map((row) => JSON.stringify(row)).join(",\n")}\n]`,
  );
  return `{\n${sections.join(",\n")}\n}\n`;
}

describe("context value rows", () => {
  it("match the stored spelling and digest of each document", async () => {
    const document = {
      texts: [...documents, ...broken].map((input) => ({
        input,
        ...spelled(input),
      })),
      bytes: bytes.map((input) => ({
        input,
        ...spelled(Buffer.from(input).toString("utf8")),
      })),
    };
    await expect(lines(document)).toMatchFileSnapshot(
      "../fixtures/context-value-rows.json",
    );
  });
});
