import { expect, it, vi } from "vitest";
import { boundedLines } from "./lines.ts";

// The bound on a line of the tunnel; the process over stdio is in
// tests/integration/computer/member-faults.test.ts.
async function passed(chunks: readonly string[]) {
  const tooLong = vi.fn();
  const lines = boundedLines(tooLong, 64);
  let out = "";
  lines.on("data", (bytes) => (out += String(bytes)));
  for (const chunk of chunks) lines.write(chunk);
  await new Promise((resolve) => lines.end(resolve));
  return { out, ids: tooLong.mock.calls.map(([id]) => id) };
}
const long = "x".repeat(200);
const next = '{"jsonrpc":"2.0","id":2}\n';

it("passes whole lines on, however they arrive", async () => {
  expect(await passed(['{"id":1}\n{"i', 'd":2}', "\n{"])).toEqual({
    out: '{"id":1}\n{"id":2}\n',
    ids: [],
  });
});

it.each([
  [`{"jsonrpc":"2.0","id":7,"params":{"a":"${long}"}}\n`, 7],
  [`{"params":{"a":"${long}","id":9},"jsonrpc":"2.0","id":7}\n`, 7],
  [`{"method":"m","params":{"a":"${long}"},"id":"a-7"}\r\n`, "a-7"],
  // Spaced as some writers space it.
  [`{ "jsonrpc": "2.0", "id" : 7 , "params": { "a": "${long}" } }\n`, 7],
  [
    `{"params":{"a":["}\\"{",{"id":9}],"b":"${long}"},"id":-7,"jsonrpc":"2.0"}\n`,
    -7,
  ],
  // An id only inside the request's parameters is not the request's.
  [`{"params":{"id":9,"a":"${long}"},"jsonrpc":"2.0"}\n`, undefined],
  // Ids and lines that are not well formed.
  [`{"id":007,"params":"${long}"}\n`, undefined],
  [`{"id":"a\u0001","params":"${long}"}\n`, undefined],
  [`{"id":{"id":1},"params":"${long}"}\n`, undefined],
  [`{"id":7,"params":"${long}"\n`, undefined],
  [`[{"id":7,"params":"${long}"}]\n`, undefined],
])("drops a line past the bound and names its id: %#", async (line, id) => {
  const chunks = [line.slice(0, 40), line.slice(40, 90), line.slice(90) + next];
  expect(await passed(chunks)).toEqual({ out: next, ids: [id] });
});
