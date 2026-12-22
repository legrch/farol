import { canonicalJson } from "./registry";
import { currentCallEntry, digest, outputText, turnKey } from "./identity";
import type { Replay, TurnMention } from "./owner";
import {
  bindingFingerprint,
  identityFromRequest,
  type ResponseRequest,
} from "./request";
import { record } from "./shape";

// Reads what a request says about tool calls into the digests and facts the
// turn owner compares. It decides nothing.

const text = (value: unknown) => (typeof value === "string" ? value : null);

// Covers a call as the host has to send it back, byte for byte.
export function callDigest(
  itemId: unknown,
  name: unknown,
  encodedArguments: unknown,
  namespace: unknown,
): string {
  return digest(
    JSON.stringify([
      text(itemId),
      text(name),
      text(encodedArguments),
      namespace === null ? null : (text(namespace) ?? false),
    ]),
  );
}

export function mentionsOf(data: ResponseRequest): TurnMention[] {
  if (!Array.isArray(data.input)) return [];
  return data.input.flatMap((item) =>
    record(item) && typeof item.call_id === "string"
      ? [
          {
            id: item.call_id,
            call:
              item.type === "function_call" ||
              item.type === "function_call_output",
          },
        ]
      : [],
  );
}

// The replay of the calls of one turn; the other items are the host's history.
export function replayOf(data: ResponseRequest, tag: string): Replay {
  const calls: { id: string; digest: string }[] = [];
  const outputs: { id: string; digest: string | null }[] = [];
  const replay = {
    key: digest(turnKey(identityFromRequest(data))),
    binding: bindingFingerprint(data),
    unreadable: !Array.isArray(data.input),
    calls,
    outputs,
  };
  if (!Array.isArray(data.input)) return replay;
  for (const item of data.input) {
    if (!currentCallEntry(item, tag) || !record(item)) continue;
    const id = String(item.call_id);
    if (item.type === "function_call") {
      calls.push({
        id,
        digest: callDigest(
          item.id,
          item.name,
          item.arguments,
          item.namespace ?? null,
        ),
      });
    } else {
      outputs.push({
        id,
        digest:
          outputText(item.output) === null
            ? null
            : digest(canonicalJson(item.output)),
      });
    }
  }
  return replay;
}

// The text of the output the owner accepted for one call.
export function outputOf(data: ResponseRequest, callId: string): string {
  const item = Array.isArray(data.input)
    ? data.input.find(
        (entry) =>
          record(entry) &&
          entry.type === "function_call_output" &&
          entry.call_id === callId,
      )
    : undefined;
  return (record(item) ? outputText(item.output) : null) ?? "";
}
