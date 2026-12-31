import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

// Production code has a production caller (ADR-0002). This is the desktop's
// check, by names and without a parser: a name that is declared once in
// `apps/desktop` and that production text writes only there has no user. A name
// with several declarations is not judged. Declarations are read off the layout
// Prettier gives: top-level ones at the margin, class members one step in.

type SourceFile = Readonly<{ path: string; text: string }>;

const admitted: Readonly<Record<string, string>> = {
  getDerivedStateFromError: "React calls it",
  listSettingsWorkspace:
    "the packaged Git journey lists each folder through the engine before it records the check",
};

const judged = /^apps\/desktop\/.*\.tsx?$/u;

// Production text: the desktop, the tooling and the root files, without tests,
// generated files, lock files, schemas and fixtures.
function production(file: string): boolean {
  return (
    /^(?:apps\/desktop\/|tooling\/|[^/]+$)/u.test(file) &&
    /\.(?:[cm]?[jt]s|[jt]sx|json|html|ya?ml|py|sh)$/u.test(file) &&
    !/\.test\.|(?:^|\/)tests\/|\/testing\/|\.fixture\./u.test(file) &&
    !/bridge\/wire\.ts$|\.d\.ts$|fixtures|schema[^/]*\.json$|lock[^/]*\.(?:json|ya?ml)$/u.test(
      file,
    )
  );
}

// Strings and regular expressions are matched too, so that a quote, a `//` or a
// `/*` inside one opens nothing. A template inside a template is not followed.
function withoutComments(text: string): string {
  return text.replace(
    /("(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|`(?:\\.|[^`\\])*`|(?<=(?:^|[(,=:[!&|?{};]|\breturn)\s*)\/(?![/*])(?:\\.|\[(?:\\.|[^\]\\\n])*\]|[^/\\[\n])+\/[dgimsuvy]*)|\/\*[\s\S]*?\*\/|\/\/.*/gmu,
    (_, quoted: string | undefined) => quoted ?? "",
  );
}

const topLevel =
  /^(?:export )?(?:default )?(?:declare )?(?:abstract )?(?:async )?(?:function\*?|const|let|class|interface|type|enum)\s+([A-Za-z_$][\w$]*)/u;
const classStart = /^(?:export )?(?:default )?(?:abstract )?class\b/u;
const modifiers =
  "(?:(?:private|public|protected|override|readonly|static|async|get|set)\\s+|\\*\\s*)*";
// A method or an accessor, or a field that holds a function.
const member = new RegExp(
  `^  ${modifiers}([A-Za-z_$][\\w$]*)\\??\\s*(?:(?:<.*>)?\\(|=\\s*(?:async\\b|function\\b|\\(|<|[\\w$]+\\s*=>))`,
  "u",
);

function declarations(text: string): string[] {
  const names: string[] = [];
  let inClass = false;
  for (const line of text.split("\n")) {
    const top = topLevel.exec(line)?.[1];
    if (top) names.push(top);
    if (classStart.test(line)) inClass = !line.endsWith("{}");
    else if (line === "}") inClass = false;
    else if (inClass) {
      const name = member.exec(line)?.[1];
      if (name && name !== "constructor") names.push(name);
    }
  }
  return names;
}

function withoutProductionUser(
  files: readonly SourceFile[],
  admittedNames: Readonly<Record<string, string>>,
): string[] {
  const written = new Map<string, number>();
  const declared = new Map<string, string[]>();
  for (const file of files) {
    if (!production(file.path)) continue;
    const text = withoutComments(file.text);
    for (const [word] of text.matchAll(/[A-Za-z_$][\w$]*/gu))
      written.set(word, (written.get(word) ?? 0) + 1);
    if (judged.test(file.path))
      for (const name of declarations(text))
        declared.set(name, [...(declared.get(name) ?? []), file.path]);
  }
  const unused = new Map(
    [...declared]
      .filter(([name, at]) => at.length === 1 && written.get(name) === 1)
      .map(([name, at]) => [name, at[0]!]),
  );
  return [
    ...[...unused]
      .filter(([name]) => !Object.hasOwn(admittedNames, name))
      .map(
        ([name, file]) =>
          `${file}: only tests use ${name}: delete it, or read the fact in the test another way`,
      ),
    ...Object.keys(admittedNames)
      .filter((name) => !unused.has(name))
      .map((name) => `admitted ${name} is not needed: delete the row`),
  ].sort();
}

const root = path.resolve(import.meta.dirname, "../..");

describe("desktop names", () => {
  it("each have a production user", () => {
    const files = execFileSync("git", ["ls-files", "-z"], {
      cwd: root,
      encoding: "utf8",
      maxBuffer: 16 * 1024 * 1024,
    })
      .split("\0")
      .filter(production)
      .map((file) => ({
        path: file,
        text: readFileSync(path.join(root, file), "utf8"),
      }));
    expect(withoutProductionUser(files, admitted)).toEqual([]);
  });

  const declaring = {
    path: "apps/desktop/a.ts",
    text: "export function alpha() {}\nexport class Box {\n  getBeta(): void {}\n}\nnew Box();\n",
  };
  const using = {
    path: "apps/desktop/b.ts",
    text: "alpha();\nbox.getBeta();\n",
  };
  const only = (name: string) =>
    `apps/desktop/a.ts: only tests use ${name}: delete it, or read the fact in the test another way`;

  it("takes a use in another production file", () => {
    expect(withoutProductionUser([declaring, using], {})).toEqual([]);
  });

  it("does not take a use in a test", () => {
    const test = { ...using, path: "apps/desktop/b.test.ts" };
    expect(withoutProductionUser([declaring, test], {})).toEqual([
      only("alpha"),
      only("getBeta"),
    ]);
  });

  it("does not take a name in a comment, and reads past `/*` in a string", () => {
    const comments = {
      path: "apps/desktop/b.ts",
      text: '// alpha\nconst glob = "src/*";\nbox.getBeta(); /* alpha */\nglob;\n',
    };
    expect(withoutProductionUser([declaring, comments], {})).toEqual([
      only("alpha"),
    ]);
  });

  it("reads past a quote in a regular expression", () => {
    const regex = {
      path: "apps/desktop/b.ts",
      text: 'const quote = /["`/]/u; // alpha\nquote;\nbox.getBeta(); // `\n',
    };
    expect(withoutProductionUser([declaring, regex], {})).toEqual([
      only("alpha"),
    ]);
  });

  it("refuses an admitted row that is not needed", () => {
    expect(
      withoutProductionUser([declaring, using], {
        alpha: "a library calls it",
      }),
    ).toEqual(["admitted alpha is not needed: delete the row"]);
  });
});
