import type { StandardSchemaWithJSON } from "@modelcontextprotocol/server";
import { z } from "zod";
import { validate, validUnicode } from "../../bridge/wire.ts";

export const IdentifierSchema = z.string().min(1).max(120);
export function relativePath(value: string, root: boolean): boolean {
  if (root && value === ".") return true;
  if (
    value.length === 0 ||
    value.length > 4096 ||
    value.startsWith("/") ||
    value.endsWith("/") ||
    value.includes("\\") ||
    [...value].some((character) => {
      const code = character.codePointAt(0);
      return code === undefined || code < 32 || code === 127;
    })
  )
    return false;
  return value
    .split("/")
    .every((part) => part !== "" && part !== "." && part !== "..");
}
// What a refusal says of an argument: the SDK gives the caller these words. They
// are not part of the advertised schema.
const pathRule =
  "a path inside the workspace with / between its parts: no leading, trailing or doubled /, no . or .. part, no backslash or control character, at most 4096 characters";
const scopeRule = `Expected "." or ${pathRule}`;
const fileRule = `Expected ${pathRule}`;
export const idRule =
  "Expected 1 to 128 of A-Z a-z 0-9 . _ : / -, starting with a letter or digit";
const textRule = "Expected UTF-8 text of at most 256 KiB without NUL";
const ScopePathSchema = z
  .string()
  .refine((value) => relativePath(value, true), scopeRule);
export const ListInputSchema = z.strictObject({
  workspaceId: IdentifierSchema,
  relativePath: ScopePathSchema,
});
export const SearchInputSchema = z.strictObject({
  workspaceId: IdentifierSchema,
  relativePath: ScopePathSchema,
  pattern: z
    .string()
    .min(1)
    .max(4096)
    .refine(
      (value) =>
        validUnicode(value) &&
        Buffer.byteLength(value, "utf8") <= 4096 &&
        !/[\u0000-\u001f\u007f]/u.test(value),
      "Expected at most 4096 bytes of UTF-8 on one line",
    ),
});
export const BootstrapInputSchema = z.strictObject({
  workspaceId: IdentifierSchema,
  relativeDirectory: ScopePathSchema,
});
export const ReadInputSchema = z.strictObject({
  workspaceId: IdentifierSchema,
  relativePath: z
    .string()
    .refine((value) => relativePath(value, false), fileRule),
  offset: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER).optional(),
  length: z.number().int().min(4).max(262144).optional(),
});
export const ReadDiagnosticInputSchema = z.strictObject({
  requestId: z.string().uuid(),
  workspaceId: IdentifierSchema,
  relativePath: z
    .string()
    .refine((value) => relativePath(value, false), fileRule),
});
const MutationTextSchema = z
  .string()
  .refine(
    (value) =>
      validUnicode(value) &&
      !value.includes("\0") &&
      Buffer.byteLength(value, "utf8") <= 262144,
    textRule,
  );
export const MutationTargetSchema = {
  operationId: z.string().refine((value) => validate("id", value), idRule),
  workspaceId: IdentifierSchema,
  relativePath: z
    .string()
    .refine((value) => relativePath(value, false), fileRule),
};
export const RemoveInputSchema = z.strictObject({
  ...MutationTargetSchema,
  expectedSha256: z.string().regex(/^[a-f0-9]{64}$/u),
});
const HashSchema = z.string().regex(/^[a-f0-9]{64}$/u);
export const ProcessIDSchema = z
  .string()
  .refine((value) => validate("id", value), idRule);
export const ProcessTargetSchema = {
  operationId: ProcessIDSchema,
  handle: ProcessIDSchema,
};
export const ProcessOffsetSchema = z
  .number()
  .int()
  .min(0)
  .max(Number.MAX_SAFE_INTEGER);
// The most a Workspace only command may write.
export const workspaceOutput = 4 * 1024 * 1024;
// One form for both modes: the mode in force says which fields are valid.
export const ProcessStartSchema = z.strictObject({
  operationId: ProcessIDSchema,
  workspaceId: IdentifierSchema.optional(),
  relativeCwd: z
    .string()
    .min(1)
    .refine(
      (value) =>
        validUnicode(value) &&
        !value.includes("\0") &&
        Buffer.byteLength(value, "utf8") <= 4096,
      "Expected at most 4096 bytes of UTF-8 without NUL",
    ),
  command: z
    .string()
    .min(1)
    .refine(
      (value) =>
        validUnicode(value) &&
        !value.includes("\0") &&
        Buffer.byteLength(value, "utf8") <= 65536,
      "Expected at most 64 KiB of UTF-8 without NUL",
    ),
  stdin: z
    .string()
    .refine(
      (value) =>
        validUnicode(value) && Buffer.byteLength(value, "utf8") <= 262144,
      "Expected at most 256 KiB of UTF-8",
    )
    .optional(),
  write: z.boolean().exactOptional(),
  access: z
    .string()
    .regex(/^(full|workspace)$/u)
    .optional(),
  keepStdinOpen: z.boolean().optional(),
});
type Start = z.infer<typeof ProcessStartSchema>;
/** A start as the engine takes it. */
type Fitted = Omit<Start, "access"> & { access?: "full" };

function fits(full: boolean, value: Start): boolean {
  if (full) return value.access === "full" && value.write === undefined;
  return (
    value.access !== "full" &&
    value.write !== undefined &&
    value.workspaceId !== undefined &&
    value.keepStdinOpen === undefined &&
    relativePath(value.relativeCwd, true)
  );
}

// The SDK normally turns a schema error into plain text. A call in the other
// mode's form needs a classified refusal before the call gate, without changing
// the listed schema.
export function startSchema(
  full: boolean,
): StandardSchemaWithJSON<unknown, Fitted | null> {
  const standard = ProcessStartSchema["~standard"];
  return {
    "~standard": {
      version: standard.version,
      vendor: standard.vendor,
      jsonSchema: standard.jsonSchema,
      async validate(value) {
        const checked = await standard.validate(value);
        if (checked.issues) return checked;
        if (!fits(full, checked.value)) return { value: null };
        // The engine takes no access for Workspace only.
        const rest: Omit<typeof checked.value, "access"> = { ...checked.value };
        Reflect.deleteProperty(rest, "access");
        return { value: full ? { ...rest, access: "full" as const } : rest };
      },
    },
  };
}

export const WriteInputSchema = z.strictObject({
  ...MutationTargetSchema,
  content: MutationTextSchema,
  expectedSha256: HashSchema.nullable(),
});
export const EditInputSchema = z.strictObject({
  ...MutationTargetSchema,
  expectedSha256: HashSchema,
  edits: z
    .array(
      z
        .strictObject({
          oldText: MutationTextSchema,
          newText: MutationTextSchema,
        })
        .refine(
          (edit) => edit.oldText !== "" && edit.oldText !== edit.newText,
          "oldText must not be empty and must differ from newText",
        ),
    )
    .min(1)
    .max(256)
    .refine(
      (edits) =>
        edits.reduce(
          (bytes, edit) =>
            bytes +
            Buffer.byteLength(edit.oldText, "utf8") +
            Buffer.byteLength(edit.newText, "utf8"),
          0,
        ) <= 262144,
      "oldText and newText together may take at most 256 KiB",
    ),
});
export const annotations = {
  readOnlyHint: true,
  destructiveHint: false,
  idempotentHint: true,
  openWorldHint: false,
} as const;
/** The hints of a tool that has an effect. */
export const effectAnnotations = {
  ...annotations,
  readOnlyHint: false,
  destructiveHint: true,
  idempotentHint: false,
};
