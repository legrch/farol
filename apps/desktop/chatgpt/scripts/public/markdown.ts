/**
 * Converts one already-correlated public DOM block, never a whole page or
 * conversation. The browser source must supply qualified visibility, stable
 * range identity, channel and completion evidence before feeding the semantic
 * reducer. The candidate message-anchor source profile uses this converter; production
 * enablement still requires native DOM qualification.
 */
export function publicMarkdownBlock(
  root: Element,
  visible: (element: Element) => boolean,
): string {
  const maximumCharacters = 256 * 1_024;
  let visited = 0;
  let characters = 0;
  const fail = (code: string): never => {
    throw new Error(code);
  };
  const bounded = (value: string): string => {
    if (value.length > maximumCharacters) fail("CHATGPT_MARKDOWN_LIMIT");
    return value;
  };
  // What a sign means is decided by the plain text before it alone: an answer is
  // read while it grows, and what was given out must stay its beginning.
  // At the opening, with only spaces and markers so far, a list, a quotation or
  // an underline can begin; in the number that begins a run, a numbered list.
  // Line breaks of the text are spaces, so no other place can begin one.
  type Run = { previous: string; place: "opening" | "number" | "text" };
  const start: Run = { previous: "", place: "opening" };
  let run = start;
  function escape(value: string): string {
    let result = "";
    for (const sign of value.replace(/\s+/gu, " ")) {
      let { previous, place } = run;
      if (sign === " " && previous === " ") continue;
      const syntax = /[.)]/u.test(sign)
        ? place === "number"
        : /[\-+=>]/u.test(sign)
          ? place === "opening"
          : /[#_]/u.test(sign)
            ? !/[\p{L}\p{N}]/u.test(previous)
            : /[\\`*[\]<~&!]/u.test(sign);
      result += syntax ? `\\${sign}` : sign;
      // A code point split between text nodes is judged once it is whole.
      previous =
        /[\uD800-\uDBFF]/u.test(previous) && /[\uDC00-\uDFFF]/u.test(sign)
          ? previous + sign
          : sign;
      if (!/[\uD800-\uDBFF]/u.test(previous)) {
        if (/\p{N}/u.test(previous))
          place = place === "text" ? "text" : "number";
        else if (place !== "opening" || !/[ \-+=>]/u.test(previous))
          place = "text";
      }
      run = { previous, place };
    }
    return result;
  }
  const omitted = new Set([
    "SCRIPT",
    "STYLE",
    "TEMPLATE",
    "NOSCRIPT",
    "BUTTON",
    "SVG",
    "INPUT",
    "TEXTAREA",
    "SELECT",
  ]);
  const rich = new Set([
    "IMG",
    "VIDEO",
    "AUDIO",
    "CANVAS",
    "IFRAME",
    "OBJECT",
    "EMBED",
  ]);
  const containers = new Set(["DIV", "SPAN", "SECTION"]);
  const blocks = new Set([
    "P",
    "DIV",
    "SECTION",
    "BLOCKQUOTE",
    "PRE",
    "UL",
    "OL",
    "TABLE",
    "HR",
    "H1",
    "H2",
    "H3",
    "H4",
    "H5",
    "H6",
  ]);

  function children(element: Element, depth: number, literal: boolean): string {
    // Only spans share plain text with their parent. List items and table
    // cells enter here directly, without passing through render.
    if (!literal && element.tagName !== "SPAN") run = start;
    let result = "";
    for (const child of element.childNodes) {
      const before = run;
      let part = render(child, depth + 1, literal);
      if (
        !literal &&
        child.nodeType === 1 &&
        (child as Element).tagName !== "SPAN"
      ) {
        // What gave out no syntax does not part the text around it.
        const parted = /[^ ]/u.test(part);
        run = parted ? start : before;
        if (!parted) part = escape(part);
      }
      if (!part) continue;
      const block =
        !literal &&
        child.nodeType === 1 &&
        blocks.has((child as Element).tagName);
      if (block && result && !result.endsWith("\n\n")) result += "\n\n";
      result = bounded(result + part + (block ? "\n\n" : ""));
    }
    return result;
  }

  function table(element: Element, depth: number): string {
    const rows: string[][] = [];
    function collect(parent: Element, level: number): void {
      if (level > 64) fail("CHATGPT_MARKDOWN_LIMIT");
      for (const node of parent.childNodes) {
        if (++visited > 8_192) fail("CHATGPT_MARKDOWN_LIMIT");
        if (node.nodeType === 3 && !(node.nodeValue ?? "").trim()) continue;
        if (node.nodeType !== 1) fail("CHATGPT_MARKDOWN_TABLE_UNSUPPORTED");
        const child = node as Element;
        if (!visible(child)) continue;
        if (["THEAD", "TBODY", "TFOOT"].includes(child.tagName)) {
          collect(child, level + 1);
          continue;
        }
        if (child.tagName !== "TR") fail("CHATGPT_MARKDOWN_TABLE_UNSUPPORTED");
        const cells: string[] = [];
        for (const cellNode of child.childNodes) {
          if (++visited > 8_192) fail("CHATGPT_MARKDOWN_LIMIT");
          if (cellNode.nodeType === 3 && !(cellNode.nodeValue ?? "").trim())
            continue;
          if (cellNode.nodeType !== 1)
            fail("CHATGPT_MARKDOWN_TABLE_UNSUPPORTED");
          const cell = cellNode as Element;
          if (
            !visible(cell) ||
            !["TH", "TD"].includes(cell.tagName) ||
            (rows.length === 0 && cell.tagName !== "TH") ||
            ["colspan", "rowspan"].some(
              (attr) => ![null, "1"].includes(cell.getAttribute(attr)),
            )
          ) {
            fail("CHATGPT_MARKDOWN_TABLE_UNSUPPORTED");
          }
          cells.push(
            children(cell, level + 2, false)
              .trim()
              .replace(/\|/gu, "\\|")
              .replace(/\n/gu, "<br>"),
          );
        }
        if (
          !cells.length ||
          (rows.length > 0 && cells.length !== rows[0]!.length)
        )
          fail("CHATGPT_MARKDOWN_TABLE_UNSUPPORTED");
        rows.push(cells);
      }
    }
    collect(element, depth);
    if (!rows.length) fail("CHATGPT_MARKDOWN_TABLE_UNSUPPORTED");
    const row = (cells: string[]) => `| ${cells.join(" | ")} |`;
    return bounded(
      [
        row(rows[0]!),
        row(rows[0]!.map(() => "---")),
        ...rows.slice(1).map(row),
      ].join("\n"),
    );
  }

  function fencedCode(code: string, codeNode: Element | undefined): string {
    const fence = "`".repeat(
      Math.max(3, ...(code.match(/`+/gu) ?? []).map((run) => run.length + 1)),
    );
    const language =
      codeNode
        ?.getAttribute("class")
        ?.match(/(?:^|\s)language-([A-Za-z0-9_+-]+)(?:\s|$)/u)?.[1] ?? "";
    return bounded(
      `${fence}${language}\n${code}${code.endsWith("\n") ? "" : "\n"}${fence}`,
    );
  }

  // Only this explicit public wrapper can project a CODE as a block. A toolbar
  // is a DIV/SPAN with a direct visible button and no code, not a label match.
  // Unknown structures or multiple/nested CODE nodes cannot be silently lost.
  function qualifiedCodeWrapper(wrapper: Element, depth: number): string {
    type Shape = {
      codes: { element: Element; depth: number }[];
      text: boolean;
      button: boolean;
      labelOnly: boolean;
    };
    const empty = (): Shape => ({
      codes: [],
      text: false,
      button: false,
      labelOnly: true,
    });
    function inspect(node: Node, level: number, literal = false): Shape {
      if (++visited > 8_192 || level > 64) fail("CHATGPT_MARKDOWN_LIMIT");
      if (node.nodeType === 3) {
        const value = node.nodeValue ?? "";
        if (!literal) {
          characters += value.length;
          if (characters > maximumCharacters) fail("CHATGPT_MARKDOWN_LIMIT");
        }
        return { ...empty(), text: !literal && /\S/u.test(value) };
      }
      if (node.nodeType === 8) return empty();
      if (node.nodeType !== 1)
        return fail("CHATGPT_MARKDOWN_CODE_WRAPPER_UNSUPPORTED");
      const element = node as Element;
      const tag = element.tagName;
      if (!visible(element)) return empty();
      if (omitted.has(tag))
        return { ...empty(), button: tag === "BUTTON" && !literal };
      if (rich.has(tag))
        return fail("CHATGPT_MARKDOWN_RICH_OUTPUT_UNSUPPORTED");
      if (literal) {
        if (tag === "BR") return empty();
        if (tag !== "SPAN")
          return fail("CHATGPT_MARKDOWN_CODE_WRAPPER_UNSUPPORTED");
        for (const child of element.childNodes) inspect(child, level + 1, true);
        return empty();
      }
      if (tag === "CODE") {
        for (const child of element.childNodes) inspect(child, level + 1, true);
        return {
          ...empty(),
          codes: [{ element, depth: level }],
          labelOnly: false,
        };
      }
      if (
        !["DIV", "SPAN", "PRE"].includes(tag) ||
        element.getAttribute("data-markdown-copy") === "code-block"
      ) {
        return fail("CHATGPT_MARKDOWN_CODE_WRAPPER_UNSUPPORTED");
      }
      const shape = empty();
      for (const child of element.childNodes) {
        const part = inspect(child, level + 1);
        shape.codes.push(...part.codes);
        if (shape.codes.length > 1)
          return fail("CHATGPT_MARKDOWN_CODE_WRAPPER_UNSUPPORTED");
        shape.text ||= part.text;
        shape.button ||= part.button;
        shape.labelOnly &&= part.labelOnly;
      }
      if (
        shape.codes.length === 0 &&
        shape.button &&
        tag !== "PRE" &&
        shape.labelOnly
      )
        shape.text = false;
      // Header labels may contain text/SPAN only. PRE or generic DIV content
      // remains visible prose and cannot be removed by a sibling control.
      shape.labelOnly &&= tag === "SPAN";
      // A control qualifies only its immediate container. Do not let that
      // evidence propagate and erase unrelated prose in an outer ancestor.
      shape.button = false;
      return shape;
    }
    const shape = empty();
    for (const child of wrapper.childNodes) {
      const part = inspect(child, depth + 1);
      shape.codes.push(...part.codes);
      if (shape.codes.length > 1)
        return fail("CHATGPT_MARKDOWN_CODE_WRAPPER_UNSUPPORTED");
      shape.text ||= part.text;
    }
    if (shape.text) return fail("CHATGPT_MARKDOWN_CODE_WRAPPER_UNSUPPORTED");
    const code = shape.codes[0];
    if (!code) return fail("CHATGPT_MARKDOWN_PENDING_CODE");
    return fencedCode(children(code.element, code.depth, true), code.element);
  }

  function render(node: Node, depth: number, literal = false): string {
    if (++visited > 8_192 || depth > 64) fail("CHATGPT_MARKDOWN_LIMIT");
    if (node.nodeType === 3) {
      const value = node.nodeValue ?? "";
      characters += value.length;
      if (characters > maximumCharacters) fail("CHATGPT_MARKDOWN_LIMIT");
      return literal ? value : escape(value);
    }
    if (node.nodeType === 8) return "";
    if (node.nodeType !== 1)
      return fail("CHATGPT_MARKDOWN_STRUCTURE_UNSUPPORTED");
    const element = node as Element;
    const tag = element.tagName;
    // Do not read descendants of a hidden node or a control.
    if (omitted.has(tag) || !visible(element)) return "";
    if (rich.has(tag)) return fail("CHATGPT_MARKDOWN_RICH_OUTPUT_UNSUPPORTED");
    if (tag === "BR") return literal ? "\n" : "  \n";
    if (literal) {
      if (!["CODE", "SPAN"].includes(tag))
        return fail("CHATGPT_MARKDOWN_STRUCTURE_UNSUPPORTED");
      return children(element, depth, true);
    }
    if (
      tag === "DIV" &&
      element.getAttribute("data-markdown-copy") === "code-block"
    ) {
      return qualifiedCodeWrapper(element, depth);
    }
    if (tag === "PRE") {
      const code = children(element, depth, true);
      const codeNode = [...element.childNodes].find(
        (child) =>
          child.nodeType === 1 &&
          (child as Element).tagName === "CODE" &&
          visible(child as Element),
      ) as Element | undefined;
      return fencedCode(code, codeNode);
    }
    if (tag === "TABLE") return table(element, depth);
    if (tag === "HR") return "---";
    if (tag === "UL" || tag === "OL") {
      const start = element.getAttribute("start");
      let number = start === null ? 1 : Number(start);
      if (!Number.isSafeInteger(number) || number < 0 || number > 1_000_000)
        return fail("CHATGPT_MARKDOWN_STRUCTURE_UNSUPPORTED");
      const items: string[] = [];
      for (const child of element.childNodes) {
        if (++visited > 8_192) fail("CHATGPT_MARKDOWN_LIMIT");
        if (child.nodeType === 3 && !(child.nodeValue ?? "").trim()) continue;
        if (child.nodeType !== 1 || (child as Element).tagName !== "LI")
          return fail("CHATGPT_MARKDOWN_STRUCTURE_UNSUPPORTED");
        if (!visible(child as Element)) continue;
        if ((child as Element).getAttribute("value") !== null)
          return fail("CHATGPT_MARKDOWN_STRUCTURE_UNSUPPORTED");
        const content = children(child as Element, depth + 1, false)
          .trim()
          .replace(/\n\n(?=[-0-9])/gu, "\n");
        const marker = tag === "OL" ? `${number++}. ` : "- ";
        items.push(
          marker + content.replace(/\n/gu, `\n${" ".repeat(marker.length)}`),
        );
      }
      return bounded(items.join("\n"));
    }
    if (tag === "CODE") {
      const code = children(element, depth, true).replace(/\n/gu, " ");
      const fence = "`".repeat(
        Math.max(1, ...(code.match(/`+/gu) ?? []).map((run) => run.length + 1)),
      );
      const padding =
        code.startsWith("`") ||
        code.endsWith("`") ||
        (/^ .* $/u.test(code) && /\S/u.test(code))
          ? " "
          : "";
      return bounded(`${fence}${padding}${code}${padding}${fence}`);
    }
    if (
      !["A", "STRONG", "B", "EM", "I", "DEL", "S", "BLOCKQUOTE", "P"].includes(
        tag,
      ) &&
      !/^H[1-6]$/u.test(tag) &&
      !containers.has(tag)
    )
      return fail("CHATGPT_MARKDOWN_STRUCTURE_UNSUPPORTED");
    const content = children(element, depth, false);
    if (tag === "A") {
      const href = element.getAttribute("href");
      if (!href) return fail("CHATGPT_MARKDOWN_PENDING_LINK");
      if (href.length > 8_192 || /[\s<>\\]/u.test(href))
        return fail("CHATGPT_MARKDOWN_LINK_UNSUPPORTED");
      let url: URL;
      try {
        url = new URL(href);
      } catch {
        return fail("CHATGPT_MARKDOWN_LINK_UNSUPPORTED");
      }
      if (
        !["https:", "http:"].includes(url.protocol) ||
        url.username ||
        url.password
      )
        return fail("CHATGPT_MARKDOWN_LINK_UNSUPPORTED");
      return bounded(`[${content}](<${href}>)`);
    }
    if (["STRONG", "B", "EM", "I", "DEL", "S"].includes(tag)) {
      const inner = content.trim();
      if (!inner) return content;
      const leading = content.slice(
        0,
        content.length - content.trimStart().length,
      );
      const trailing = content.slice(content.trimEnd().length);
      const marker =
        tag === "STRONG" || tag === "B"
          ? "**"
          : tag === "EM" || tag === "I"
            ? "*"
            : "~~";
      return `${leading}${marker}${inner}${marker}${trailing}`;
    }
    if (/^H[1-6]$/u.test(tag))
      return `${"#".repeat(Number(tag[1]))} ${content.trim()}`;
    if (tag === "BLOCKQUOTE")
      return content
        .trim()
        .split("\n")
        .map((line) => `> ${line}`)
        .join("\n");
    if (tag === "P" || containers.has(tag)) return content;
    return fail("CHATGPT_MARKDOWN_STRUCTURE_UNSUPPORTED");
  }
  return bounded(render(root, 0)).trim();
}
