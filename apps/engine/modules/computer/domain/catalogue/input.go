package catalogue

import (
	"regexp"
	"strings"
	"unicode/utf8"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/input"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// What a refusal says of an argument, in words the published schema has not.
const (
	pathRule    = "a path inside the workspace with / between its parts: no leading, trailing or doubled /, no . or .. part, no backslash or control character, at most 4096 characters"
	idRule      = "Expected 1 to 128 of A-Z a-z 0-9 . _ : / -, starting with a letter or digit"
	textRule    = "Expected UTF-8 text of at most 256 KiB without NUL"
	pairRule    = "oldText must not be empty and must differ from newText"
	totalRule   = "oldText and newText together may take at most 256 KiB"
	patternRule = "Expected at most 4096 bytes of UTF-8 on one line"
	commandRule = "Expected at most 64 KiB of UTF-8 without NUL"
	stdinRule   = "Expected at most 256 KiB of UTF-8"
	messageRule = "Expected at most 8 KiB of UTF-8 without NUL"
	cursorRule  = "Expected at most 128 bytes"
	cancelRule  = "cancelOperationId must differ from operationId"
	cwdRule     = "Expected at most 4096 bytes of UTF-8 without NUL"
)

const (
	window = 256 << 10 // the most text one call takes
	safe   = 1<<53 - 1
	// workspaceOutput is the most a Workspace only command may write.
	workspaceOutput = 4 << 20
)

func object(fields ...input.Field) input.Schema {
	return input.Schema{
		Kind:   input.Object,
		Fields: fields,
	}
}

func field(name string, schema input.Schema) input.Field {
	return input.Field{
		Name:   name,
		Schema: schema,
	}
}

func optional(name string, schema input.Schema) input.Field {
	return input.Field{
		Name:     name,
		Optional: true,
		Schema:   schema,
	}
}

func bounded(kind input.Kind, least, most int64) input.Schema {
	return input.Schema{
		Kind:  kind,
		Least: &least,
		Most:  &most,
	}
}

func matching(pattern string) input.Schema {
	return input.Schema{
		Kind:    input.Text,
		Pattern: pattern,
	}
}

// ruled is a text with a rule of its own; least is one for a text that may not
// be empty.
func ruled(least int64, words string, rule func(string) bool) input.Schema {
	schema := input.Schema{
		Kind:  input.Text,
		Words: words,
		Rule: func(value any) bool {
			text, _ := value.(string)
			return rule(text)
		},
	}
	if least > 0 {
		schema.Least = &least
	}
	return schema
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

// plain is well-formed text of at most a number of bytes and without NUL.
func plain(text string, most int) bool {
	return utf8.ValidString(text) && len(text) <= most && !strings.Contains(text, "\x00")
}

func control(text string) bool {
	return strings.ContainsFunc(text, func(r rune) bool { return r < ' ' || r == 0x7F })
}

// inside is a path below a workspace's root, by its spelling only. Half of a
// surrogate pair passes here; the wire refuses it when the request is made.
func inside(path string) bool {
	return input.Units(path) <= 4096 && mutation.RelativePath(strings.ToValidUTF8(path, "\uFFFD"))
}

var (
	flag   = input.Schema{Kind: input.Flag}
	digest = matching(hexdigest.Pattern)
	uuid   = input.Schema{
		Kind:    input.Text,
		Format:  "uuid",
		Pattern: input.UUID,
	}
	workspace = bounded(input.Text, 1, 120)
	id        = ruled(0, idRule, identifier.MatchString)
	scope     = ruled(0, `Expected "." or `+pathRule, func(path string) bool { return path == "." || inside(path) })
	file      = ruled(0, "Expected "+pathRule, inside)
	content   = ruled(0, textRule, func(text string) bool { return plain(text, window) })
	position  = bounded(input.Count, 0, safe)
	taskID    = matching("^t-[0-9a-f]{24}$")
	message   = ruled(1, messageRule, func(text string) bool { return plain(text, 8<<10) })
)

// WorkspaceForm says whether a command start fits Workspace only: a workspace,
// a directory inside it, an explicit write and no input held open.
func WorkspaceForm(start *document.Object) bool {
	_, write := start.Member("write")
	_, folder := start.Member("workspaceId")
	_, open := start.Member("keepStdinOpen")
	return write && folder && !open && start.Text("access") != "full" && scope.Check(start.Text("relativeCwd")) == ""
}

// FullForm says whether a command start fits Full access: the access named and
// no write, not even false.
func FullForm(start *document.Object) bool {
	_, write := start.Member("write")
	return !write && start.Text("access") == "full"
}

// WorkspaceWindow says whether a read of a command fits Workspace only: no tail
// and no position past what such a command can write.
func WorkspaceWindow(read *document.Object) bool {
	return !read.Flag("tail") && read.Count("stdoutOffset") <= workspaceOutput && read.Count("stderrOffset") <= workspaceOutput
}

func nullable(schema input.Schema) input.Schema {
	schema.Nullable = true
	return schema
}

// target is what names one change, with what the change needs after it.
func target(more ...input.Field) input.Schema {
	return object(append([]input.Field{field("operationId", id), field("workspaceId", workspace), field("relativePath", file)}, more...)...)
}

func sizes(edit any) (from, to string) {
	object, _ := edit.(*document.Object)
	return object.Text("oldText"), object.Text("newText")
}

func edits() input.Schema {
	edit := object(field("oldText", content), field("newText", content))
	edit.Words, edit.Rule = pairRule, func(value any) bool {
		from, to := sizes(value)
		return from != "" && from != to
	}
	list := bounded(input.List, 1, 256)
	list.Items = &edit
	list.Words, list.Rule = totalRule, func(value any) bool {
		total := 0
		items, _ := value.([]any)
		for _, item := range items {
			from, to := sizes(item)
			total += len(from) + len(to)
		}
		return total <= window
	}
	return list
}

func search() input.Schema {
	pattern := ruled(1, patternRule, func(text string) bool {
		return utf8.ValidString(text) && len(text) <= 4096 && !control(text)
	})
	pattern.Most = new(int64(4096))
	return pattern
}

func cancel() input.Schema {
	schema := object(field("operationId", id), field("handle", id), field("cancelOperationId", id))
	schema.Words, schema.Rule = cancelRule, func(value any) bool {
		object, _ := value.(*document.Object)
		return object.Text("cancelOperationId") != object.Text("operationId")
	}
	return schema
}

func follow(more ...input.Field) input.Schema {
	return object(append([]input.Field{field("operationId", uuid), field("taskId", taskID), field("dispatchId", id)}, more...)...)
}
