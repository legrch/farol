import fs from "node:fs";
import path from "node:path";
import { parse } from "@babel/parser";

// Include implementations for open `code: string` contracts as well as closed
// result types. This is a conservative superset of the observed result surface;
// new source files below these owners are discovered without editing this list.
const roots = [
  "src/modules/release",
  "apps/engine/modules/computer",
  "apps/engine/modules/chat",
  "apps/engine/modules/task",
  "apps/engine/modules/release",
  "pkg/envelope",
  "pkg/server",
  "pkg/socket",
  "apps/desktop",
];
const fields = new Set([
  "status",
  "state",
  "phase",
  "outcome",
  "code",
  "error",
  "reason",
]);
const isCode = (value: string) =>
  /^(?:[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+|chat_browser_[a-z_]+|computer_mcp_[a-z_]+)$/u.test(
    value,
  );

type Node = {
  type?: string;
  value?: unknown;
  name?: string;
  [key: string]: unknown;
};
function walk(value: unknown, visit: (node: Node) => void): void {
  if (!value || typeof value !== "object") return;
  if (Array.isArray(value)) {
    value.forEach((child) => walk(child, visit));
    return;
  }
  const node = value as Node;
  visit(node);
  for (const [key, child] of Object.entries(node))
    if (
      ![
        "loc",
        "start",
        "end",
        "comments",
        "leadingComments",
        "trailingComments",
        "innerComments",
      ].includes(key)
    )
      walk(child, visit);
}

export function declaredOperationOutcomes(): Map<string, Set<string>> {
  const inventory = new Map<string, Set<string>>();
  const add = (value: string, file: string) => {
    // Names of the system's own things, not codes a producer can return.
    const named = ["ACCESS_TOKEN", "O_NOFOLLOW", "O_CLOEXEC", "ABORT_ERR"];
    if (!value || [...named, "SSL_CERT_FILE", "SSL_CERT_DIR"].includes(value))
      return;
    const sources = inventory.get(value) ?? new Set<string>();
    sources.add(file);
    inventory.set(value, sources);
  };
  const sources = new Set<string>();
  const discover = (root: string) => {
    for (const entry of fs.readdirSync(root, { withFileTypes: true })) {
      const file = path.posix.join(root, entry.name);
      if (
        entry.isDirectory() &&
        // Quit trace/progress stages are content-free diagnostics, never
        // operation results; their records are not Activity outcomes.
        ![
          "apps/desktop/renderer",
          // The mapping itself is not a producer of codes.
          "apps/desktop/ipc/operations",
          "apps/desktop/operations",
          "apps/desktop/quit",
        ].includes(file)
      )
        discover(file);
      else if (
        /\.(?:ts|go)$/u.test(file) &&
        !/(?:_test\.go|\.test\.ts)$/u.test(file) &&
        // The rules that read an answer are not a producer of codes: the errno
        // words they compare are the desktop's, as apps/desktop/operations is.
        file !== "apps/engine/modules/computer/domain/audit/outcome.go" &&
        // Its failures end in the drain, which answers with a code of its own.
        file !== "apps/desktop/update/issued.ts"
      )
        sources.add(file);
    }
  };
  roots.forEach(discover);
  // The connector process operations, which classify preparation failures,
  // live under apps/engine/modules/computer and are discovered above. Scan these actual
  // producers as well.
  for (const file of [
    // New trusted Go ingress owners return lower-case outcome codes that
    // cannot be discovered from the module-domain error constants alone.
    "apps/engine/modules/computer/inbound/rpc/check/refusal.go",
  ])
    sources.add(file);
  for (const file of sources) {
    const source = fs.readFileSync(file, "utf8");
    if (file.endsWith(".go")) {
      // Tokenize Go comments and strings together so comments cannot introduce
      // fake codes. Go's closed typed outcome constants use string literals.
      for (const match of source.matchAll(
        /\/\*[\s\S]*?\*\/|\/\/[^\n]*|"(?:\\.|[^"\\])*"|`[^`]*`/gu,
      )) {
        if (!match[0].startsWith('"')) continue;
        const value = match[0].slice(1, -1);
        if (typeof value === "string" && isCode(value)) add(value, file);
      }
      const uncommented = source.replace(/\/\*[\s\S]*?\*\/|\/\/[^\n]*/gu, "");
      // The public Go desktop.Outcome.Code field includes lower-case codes.
      // Scan that exact result field, not arbitrary strings or comments.
      if (
        file === "apps/engine/modules/computer/inbound/rpc/check/refusal.go"
      ) {
        for (const match of uncommented.matchAll(/\bCode\s*:\s*"([^"\n]+)"/gu))
          add(match[1]!, file);
      }
      for (const match of uncommented.matchAll(
        /\b\w+\s+([A-Za-z]*(?:Phase|Outcome|State|Status|Code|Reason)|Cleanup)\s*=\s*"([^"\n]+)"/gu,
      )) {
        // Native refusal reasons qualify PROCESS_NATIVE_REFUSED; they are not
        // independent operation outcomes. Keep scanning all other result types.
        if (match[1] !== "NativeRefusalReason") add(match[2]!, file);
      }
      continue;
    }
    const tree = parse(source, {
      sourceType: "module",
      plugins: ["typescript", "jsx"],
    });
    // Excerpt state/reason classify redaction and a lookup's status says what
    // the log still holds, neither an operation outcome. Their generic values
    // must not be promoted into the operation result mapping.
    const nonOutcomeProperties: { start: number; end: number }[] = [];
    if (
      file === "apps/desktop/bridge/wire.ts" ||
      file === "apps/desktop/mcp/call/options.ts"
    )
      walk(tree, (node) => {
        if (
          node.type === "TSInterfaceDeclaration" &&
          [
            "ComputerProcessAuditExcerpt",
            "OperationLogLookupResponse",
          ].includes((node.id as Node)?.name as string) &&
          typeof node.start === "number" &&
          typeof node.end === "number"
        )
          nonOutcomeProperties.push({ start: node.start, end: node.end });
        if (
          node.type === "TSInterfaceDeclaration" &&
          ["ComputerReadRefusal", "ComputerCatalogueEntryRefusal"].includes(
            (node.id as Node)?.name as string,
          )
        )
          walk(node.body, (property) => {
            if (
              property.type === "TSPropertySignature" &&
              (property.key as Node)?.name === "reason" &&
              typeof property.start === "number" &&
              typeof property.end === "number"
            )
              nonOutcomeProperties.push({
                start: property.start,
                end: property.end,
              });
          });
        if (
          file === "apps/desktop/mcp/call/options.ts" &&
          node.type === "TSPropertySignature" &&
          (node.key as Node)?.name === "diagnosticLookup" &&
          typeof node.start === "number" &&
          typeof node.end === "number"
        )
          nonOutcomeProperties.push({ start: node.start, end: node.end });
      });
    walk(tree, (node) => {
      if (
        node.type === "TSPropertySignature" &&
        typeof node.start === "number" &&
        typeof node.end === "number" &&
        nonOutcomeProperties.some(
          (range) =>
            Number(node.start) >= range.start && Number(node.end) <= range.end,
        )
      )
        return;
      if (
        node.type === "StringLiteral" &&
        typeof node.value === "string" &&
        isCode(node.value)
      )
        add(node.value, file);
      if (
        node.type === "NewExpression" &&
        (node.callee as Node)?.name === "BridgeError"
      ) {
        walk(node.arguments, (literal) => {
          if (
            literal.type === "StringLiteral" &&
            typeof literal.value === "string"
          )
            add(literal.value, file);
        });
      }
      if (node.type !== "ObjectProperty" && node.type !== "TSPropertySignature")
        return;
      const key = node.key as Node | undefined;
      if (!key || !fields.has(key.name ?? String(key.value))) return;
      // Only closed schemas/types and literal result fields; never traverse
      // function bodies or unrelated payload objects under an open error field.
      const collectType = (value: unknown): void => {
        if (!value || typeof value !== "object") return;
        const type = value as Node;
        if (type.type === "TSTypeAnnotation") collectType(type.typeAnnotation);
        else if (type.type === "TSUnionType")
          (type.types as unknown[]).forEach(collectType);
        else if (type.type === "TSLiteralType") {
          const literal = type.literal as Node;
          if (
            literal.type === "StringLiteral" &&
            typeof literal.value === "string"
          )
            add(literal.value, file);
        }
      };
      if (node.type === "TSPropertySignature") collectType(node.typeAnnotation);
      else if (
        typeof (node.value as Node)?.value === "string" &&
        ["error", "code", "reason"].includes(key.name ?? String(key.value))
      ) {
        const literal = (node.value as Node).value as string;
        if (literal !== "custom") add(literal, file);
      } else if (
        /contract\.ts$|release\/domain\/installed-update\.ts$/u.test(file)
      ) {
        let value = node.value as Node | undefined;
        while (value?.type === "CallExpression") {
          const callee = value.callee as Node;
          const property = callee.property as Node | undefined;
          const receiver = callee.object as Node | undefined;
          if (
            receiver?.type === "Identifier" &&
            receiver.name === "z" &&
            ["enum", "literal"].includes(property?.name ?? "")
          ) {
            walk(value.arguments, (literal) => {
              if (
                literal.type === "StringLiteral" &&
                typeof literal.value === "string"
              )
                add(literal.value, file);
            });
            break;
          }
          value = receiver;
        }
      }
    });
  }
  return inventory;
}
