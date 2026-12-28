// What every coding_ tool shares: how the log names it and how it takes an ID.
import { z } from "zod";
import type { OperationMetadata } from "../../operations/recorder";
import { validate } from "../../bridge/wire.ts";
import { idRule } from "../answer/inputs.ts";
import { operationTarget } from "../answer/target.ts";

// The log keeps the kind and request ID: no task text, message or result.
export const entry = (kind: OperationMetadata["kind"]): OperationMetadata => ({
  source: "ChatGPT",
  kind,
  target: operationTarget({}),
});
export const id = z.string().refine((value) => validate("id", value), idRule);
export const taskId = z.string().regex(/^t-[0-9a-f]{24}$/u);
