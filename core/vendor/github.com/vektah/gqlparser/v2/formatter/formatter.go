package formatter

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
)

type Formatter interface {
	FormatSchema(schema *ast.Schema)
	FormatSchemaDocument(doc *ast.SchemaDocument)
	FormatQueryDocument(doc *ast.QueryDocument)
}

//nolint:revive // Ignore "stuttering" name formatter.FormatterOption
type FormatterOption func(*formatter)

// WithIndent uses the given string for indenting block bodies in the output,
// instead of the default, `"\t"`.
func WithIndent(indent string) FormatterOption {
	return func(f *formatter) {
		f.indent = indent
	}
}

// WithComments includes comments from the source/AST in the formatted output.
func WithComments() FormatterOption {
	return func(f *formatter) {
		f.emitComments = true
	}
}

// WithBuiltin includes builtin fields/directives/etc from the source/AST in the formatted output.
func WithBuiltin() FormatterOption {
	return func(f *formatter) {
		f.emitBuiltin = true
		f.emitIntrospection = true
	}
}

// WithNonIntrospectionBuiltin includes builtin fields/directives/etc from the
// source/AST in the formatted output, but excludes the introspection types and
// fields that starts with "__".
func WithNonIntrospectionBuiltin() FormatterOption {
	return func(f *formatter) {
		f.emitBuiltin = true
	}
}

// WithoutDescription excludes GQL description from the source/AST in the formatted output.
func WithoutDescription() FormatterOption {
	return func(f *formatter) {
		f.omitDescription = true
	}
}

// WithCompacted enables compacted output, which removes all unnecessary whitespace.
func WithCompacted() FormatterOption {
	return func(f *formatter) {
		f.compacted = true
	}
}

func NewFormatter(w io.Writer, options ...FormatterOption) Formatter {
	f := &formatter{
		indent: "\t",
		writer: w,
		// The output starts a line, so its first token gets no space.
		lineHead: true,
	}
	for _, opt := range options {
		opt(f)
	}
	return f
}

type formatter struct {
	writer io.Writer

	indent            string
	indentSize        int
	emitBuiltin       bool
	emitIntrospection bool
	emitComments      bool
	omitDescription   bool
	compacted         bool

	lineHead bool
	// glueNext is set when the last token written glues to the next one.
	glueNext bool
}

// A punct is a punctuation token that glues to a neighbour. Spacing is a
// property of the tokens: two tokens on a line are separated by a space
// unless the first glues to what follows it or the second glues to what
// precedes it. Tokens not listed here, such as words, values, "{" and "=",
// are spaced on both sides.
type punct struct {
	text       string
	glueBefore bool
	glueAfter  bool
}

var (
	colon      = punct{text: ":", glueBefore: true}
	comma      = punct{text: ",", glueBefore: true}
	dollar     = punct{text: "$", glueAfter: true}
	at         = punct{text: "@", glueAfter: true}
	hash       = punct{text: "#", glueAfter: true}
	parenClose = punct{text: ")", glueBefore: true}

	// argsOpen opens arguments, which follow their name directly: f(a: 1).
	argsOpen = punct{text: "(", glueBefore: true, glueAfter: true}
	// listOpen opens variable definitions, which are set apart from the
	// operation or fragment name: query Q ($a: Int).
	listOpen = punct{text: "(", glueAfter: true}
	// spreadGlued is a fragment spread in compacted output: ...F.
	spreadGlued = punct{text: "...", glueAfter: true}
)

// writeString writes s through the writer's WriteString when it has one,
// as bytes.Buffer, strings.Builder, os.File and io.Discard do, which
// saves copying every token into a new []byte.
func (f *formatter) writeString(s string) {
	_, _ = io.WriteString(f.writer, s)
}

// writeToken writes s after the indent at the start of a line, and
// otherwise after a space unless either neighbour glues to the other.
func (f *formatter) writeToken(s string, glueBefore, glueAfter bool) *formatter {
	if f.lineHead {
		f.writeString(strings.Repeat(f.indent, f.indentSize))
		f.lineHead = false
	} else if !f.glueNext && !glueBefore {
		f.writeString(" ")
	}
	f.writeString(s)
	f.glueNext = glueAfter

	return f
}

func (f *formatter) WriteNewline() *formatter {
	f.writeString("\n")
	f.lineHead = true
	f.glueNext = false

	return f
}

// WriteWord writes a name, keyword or type, trimmed and spaced on both sides.
func (f *formatter) WriteWord(word string) *formatter {
	return f.writeToken(strings.TrimSpace(word), false, false)
}

// WritePunct writes p, spaced as its glue says.
func (f *formatter) WritePunct(p punct) *formatter {
	return f.writeToken(p.text, p.glueBefore, p.glueAfter)
}

// WriteText writes s unchanged and spaced like a word. Description lines
// and comment text keep their leading spaces; values and braces have none
// to trim, so they skip the cost of trimming.
func (f *formatter) WriteText(s string) *formatter {
	return f.writeToken(s, false, false)
}

// WriteDescription writes s as a block string. It always ends with a
// newline, which formatParenList relies on to lay out described items.
func (f *formatter) WriteDescription(s string) *formatter {
	if s == "" || f.omitDescription {
		return f
	}

	f.WriteText(`"""`)
	// An unescaped """ in the description would end the block string early.
	ss := strings.Split(strings.ReplaceAll(s, `"""`, `\"""`), "\n")
	f.WriteNewline()
	for _, s := range ss {
		f.WriteText(s).WriteNewline()
	}

	f.WriteText(`"""`).WriteNewline()

	return f
}

func (f *formatter) IncrementIndent() {
	f.indentSize++
}

func (f *formatter) DecrementIndent() {
	f.indentSize--
}

func (f *formatter) FormatSchema(schema *ast.Schema) {
	if schema == nil {
		return
	}

	f.FormatCommentGroup(schema.Comment)

	var inSchema bool
	startSchema := func() {
		if !inSchema {
			inSchema = true

			f.WriteWord("schema")

			f.FormatDirectiveList(schema.SchemaDirectives)

			f.WriteText("{").WriteNewline()
			f.IncrementIndent()
		}
	}

	needSchema := (schema.Query != nil && schema.Query.Name != "Query") ||
		(schema.Mutation != nil && schema.Mutation.Name != "Mutation") ||
		(schema.Subscription != nil && schema.Subscription.Name != "Subscription")

	if needSchema && schema.Query != nil {
		startSchema()
		f.WriteWord("query").WritePunct(colon)
		f.WriteWord(schema.Query.Name).WriteNewline()
	}
	if needSchema && schema.Mutation != nil {
		startSchema()
		f.WriteWord("mutation").WritePunct(colon)
		f.WriteWord(schema.Mutation.Name).WriteNewline()
	}
	if needSchema && schema.Subscription != nil {
		startSchema()
		f.WriteWord("subscription").WritePunct(colon)
		f.WriteWord(schema.Subscription.Name).WriteNewline()
	}
	if inSchema {
		f.DecrementIndent()
		f.WriteText("}").WriteNewline()
	} else if len(schema.SchemaDirectives) > 0 {
		// Schema definition is omitted from output, but it has
		// directives. Output them as the schema extension to not loose
		// them
		f.WriteWord("extend").WriteWord("schema")

		f.FormatDirectiveList(schema.SchemaDirectives)

		f.WriteNewline()
	}

	directiveNames := make([]string, 0, len(schema.Directives))
	for name := range schema.Directives {
		directiveNames = append(directiveNames, name)
	}
	sort.Strings(directiveNames)
	for _, name := range directiveNames {
		f.FormatDirectiveDefinition(schema.Directives[name])
	}

	typeNames := make([]string, 0, len(schema.Types))
	for name := range schema.Types {
		typeNames = append(typeNames, name)
	}
	sort.Strings(typeNames)
	for _, name := range typeNames {
		f.FormatDefinition(schema.Types[name], false)
	}
}

func (f *formatter) FormatSchemaDocument(doc *ast.SchemaDocument) {
	// TODO emit by position based order

	if doc == nil {
		return
	}

	f.FormatSchemaDefinitionList(doc.Schema, false)
	f.FormatSchemaDefinitionList(doc.SchemaExtension, true)

	f.FormatDirectiveDefinitionList(doc.Directives)

	f.FormatDefinitionList(doc.Definitions, false)
	f.FormatDefinitionList(doc.Extensions, true)
	f.FormatDirectiveExtensionList(doc.DirectiveExtensions)

	// doc.Comment is end of file comment, so emit last
	f.FormatCommentGroup(doc.Comment)
}

func (f *formatter) FormatQueryDocument(doc *ast.QueryDocument) {
	// TODO emit by position based order

	if doc == nil {
		return
	}

	f.FormatCommentGroup(doc.Comment)

	f.FormatOperationList(doc.Operations)
	f.FormatFragmentDefinitionList(doc.Fragments)
}

func (f *formatter) FormatSchemaDefinitionList(lists ast.SchemaDefinitionList, extension bool) {
	if len(lists) == 0 {
		return
	}

	var (
		beforeDescComment      = new(ast.CommentGroup)
		afterDescComment       = new(ast.CommentGroup)
		endOfDefinitionComment = new(ast.CommentGroup)
		description            string
	)

	var descriptionSb284 strings.Builder
	for _, def := range lists {
		if def.BeforeDescriptionComment != nil {
			beforeDescComment.List = append(
				beforeDescComment.List,
				def.BeforeDescriptionComment.List...)
		}
		if def.AfterDescriptionComment != nil {
			afterDescComment.List = append(
				afterDescComment.List,
				def.AfterDescriptionComment.List...)
		}
		if def.EndOfDefinitionComment != nil {
			endOfDefinitionComment.List = append(
				endOfDefinitionComment.List,
				def.EndOfDefinitionComment.List...)
		}
		descriptionSb284.WriteString(def.Description)
	}
	description += descriptionSb284.String()

	f.FormatCommentGroup(beforeDescComment)
	f.WriteDescription(description)
	f.FormatCommentGroup(afterDescComment)

	if extension {
		f.WriteWord("extend")
	}
	f.WriteWord("schema")

	f.IncrementIndent()
	for _, def := range lists {
		f.FormatDirectiveList(def.Directives)
	}
	f.DecrementIndent()

	// Don't output empty schema definition block for extensions
	if !extension || !f.IsSchemaDefinitionsEmpty(lists) {
		f.WriteText("{").WriteNewline()
		f.IncrementIndent()

		for _, def := range lists {
			f.FormatSchemaDefinition(def)
		}

		f.FormatCommentGroup(endOfDefinitionComment)

		f.DecrementIndent()
		f.WriteText("}")
	}

	f.WriteNewline()
}

// Return true if schema definitions is empty (besides directives), false otherwise
func (f *formatter) IsSchemaDefinitionsEmpty(lists ast.SchemaDefinitionList) bool {
	for _, def := range lists {
		if len(def.OperationTypes) > 0 {
			return false
		}
	}
	return true
}

func (f *formatter) FormatSchemaDefinition(def *ast.SchemaDefinition) {
	f.FormatOperationTypeDefinitionList(def.OperationTypes)
}

func (f *formatter) FormatOperationTypeDefinitionList(lists ast.OperationTypeDefinitionList) {
	for _, def := range lists {
		f.FormatOperationTypeDefinition(def)
	}
}

func (f *formatter) FormatOperationTypeDefinition(def *ast.OperationTypeDefinition) {
	f.FormatCommentGroup(def.Comment)
	f.WriteWord(string(def.Operation)).WritePunct(colon)
	f.WriteWord(def.Type)
	f.WriteNewline()
}

func (f *formatter) FormatFieldList(fieldList ast.FieldList, endOfDefComment *ast.CommentGroup) {
	if len(fieldList) == 0 {
		return
	}

	f.WriteText("{").WriteNewline()
	f.IncrementIndent()

	for _, field := range fieldList {
		f.FormatFieldDefinition(field)
	}

	f.FormatCommentGroup(endOfDefComment)

	f.DecrementIndent()
	f.WriteText("}")
}

func (f *formatter) FormatFieldDefinition(field *ast.FieldDefinition) {
	if !f.emitIntrospection && strings.HasPrefix(field.Name, "__") {
		return
	}
	if !f.emitBuiltin &&
		(field.Position != nil && field.Position.Src != nil && field.Position.Src.BuiltIn) {
		return
	}

	f.FormatCommentGroup(field.BeforeDescriptionComment)

	f.WriteDescription(field.Description)

	f.FormatCommentGroup(field.AfterDescriptionComment)

	f.WriteWord(field.Name)
	f.FormatArgumentDefinitionList(field.Arguments)
	f.WritePunct(colon)
	f.FormatType(field.Type)

	if field.DefaultValue != nil {
		f.WriteWord("=")
		f.FormatValue(field.DefaultValue)
	}

	f.FormatDirectiveList(field.Directives)

	f.WriteNewline()
}

func (f *formatter) FormatArgumentDefinitionList(lists ast.ArgumentDefinitionList) {
	formatParenList(
		f,
		argsOpen,
		lists,
		func(arg *ast.ArgumentDefinition) bool { return arg.Description != "" },
		(*formatter).FormatArgumentDefinition,
	)
}

func (f *formatter) FormatArgumentDefinition(def *ast.ArgumentDefinition) {
	f.FormatCommentGroup(def.BeforeDescriptionComment)
	f.WriteDescription(def.Description)
	f.FormatCommentGroup(def.AfterDescriptionComment)

	f.WriteWord(def.Name).WritePunct(colon)
	f.FormatType(def.Type)

	if def.DefaultValue != nil {
		f.WriteWord("=")
		f.FormatValue(def.DefaultValue)
	}

	f.FormatDirectiveList(def.Directives)
}

func (f *formatter) FormatDirectiveLocation(location ast.DirectiveLocation) {
	f.WriteWord(string(location))
}

func (f *formatter) FormatDirectiveDefinitionList(lists ast.DirectiveDefinitionList) {
	if len(lists) == 0 {
		return
	}

	for _, dec := range lists {
		f.FormatDirectiveDefinition(dec)
	}
}

func (f *formatter) FormatDirectiveDefinition(def *ast.DirectiveDefinition) {
	if !f.emitBuiltin &&
		(def.Position != nil && def.Position.Src != nil && def.Position.Src.BuiltIn) {
		return
	}

	f.FormatCommentGroup(def.BeforeDescriptionComment)

	f.WriteDescription(def.Description)

	f.FormatCommentGroup(def.AfterDescriptionComment)

	f.WriteWord("directive").WritePunct(at).WriteWord(def.Name)

	f.FormatArgumentDefinitionList(def.Arguments)

	f.FormatDirectiveList(def.Directives)

	if def.IsRepeatable {
		f.WriteWord("repeatable")
	}

	if len(def.Locations) != 0 {
		f.WriteWord("on")

		for idx, dirLoc := range def.Locations {
			f.FormatDirectiveLocation(dirLoc)

			if idx != len(def.Locations)-1 {
				f.WriteWord("|")
			}
		}
	}

	f.WriteNewline()
}

func (f *formatter) FormatDirectiveExtensionList(exts ast.DirectiveDefinitionList) {
	for _, ext := range exts {
		f.FormatDirectiveExtension(ext)
	}
}

func (f *formatter) FormatDirectiveExtension(ext *ast.DirectiveDefinition) {
	f.FormatCommentGroup(ext.AfterDescriptionComment)

	f.WriteWord("extend").WriteWord("directive").WritePunct(at).WriteWord(ext.Name)

	f.FormatDirectiveList(ext.Directives)

	f.WriteNewline()
}

func (f *formatter) FormatDefinitionList(lists ast.DefinitionList, extend bool) {
	if len(lists) == 0 {
		return
	}

	for _, dec := range lists {
		f.FormatDefinition(dec, extend)
	}
}

func (f *formatter) FormatDefinition(def *ast.Definition, extend bool) {
	if !f.emitIntrospection && strings.HasPrefix(def.Name, "__") {
		return
	}
	if !f.emitBuiltin && def.BuiltIn {
		return
	}

	f.FormatCommentGroup(def.BeforeDescriptionComment)

	f.WriteDescription(def.Description)

	f.FormatCommentGroup(def.AfterDescriptionComment)

	if extend {
		f.WriteWord("extend")
	}

	switch def.Kind {
	case ast.Scalar:
		f.WriteWord("scalar").WriteWord(def.Name)

	case ast.Object:
		f.WriteWord("type").WriteWord(def.Name)

	case ast.Interface:
		f.WriteWord("interface").WriteWord(def.Name)

	case ast.Union:
		f.WriteWord("union").WriteWord(def.Name)

	case ast.Enum:
		f.WriteWord("enum").WriteWord(def.Name)

	case ast.InputObject:
		f.WriteWord("input").WriteWord(def.Name)
	}

	if len(def.Interfaces) != 0 {
		f.WriteWord("implements").WriteWord(strings.Join(def.Interfaces, " & "))
	}

	f.FormatDirectiveList(def.Directives)

	if len(def.Types) != 0 {
		f.WriteWord("=").WriteWord(strings.Join(def.Types, " | "))
	}

	f.FormatFieldList(def.Fields, def.EndOfDefinitionComment)

	f.FormatEnumValueList(def.EnumValues, def.EndOfDefinitionComment)

	f.WriteNewline()
}

func (f *formatter) FormatEnumValueList(
	lists ast.EnumValueList,
	endOfDefComment *ast.CommentGroup,
) {
	if len(lists) == 0 {
		return
	}

	f.WriteText("{").WriteNewline()
	f.IncrementIndent()

	for _, v := range lists {
		f.FormatEnumValueDefinition(v)
	}

	f.FormatCommentGroup(endOfDefComment)

	f.DecrementIndent()
	f.WriteText("}")
}

func (f *formatter) FormatEnumValueDefinition(def *ast.EnumValueDefinition) {
	f.FormatCommentGroup(def.BeforeDescriptionComment)

	f.WriteDescription(def.Description)

	f.FormatCommentGroup(def.AfterDescriptionComment)

	f.WriteWord(def.Name)
	f.FormatDirectiveList(def.Directives)

	f.WriteNewline()
}

func (f *formatter) FormatOperationList(lists ast.OperationList) {
	for _, def := range lists {
		f.FormatOperationDefinition(def)
	}
}

func (f *formatter) FormatOperationDefinition(def *ast.OperationDefinition) {
	f.FormatCommentGroup(def.Comment)

	f.WriteDescription(def.Description)

	f.WriteWord(string(def.Operation))
	open := listOpen
	if def.Name != "" {
		f.WriteWord(def.Name)
		if f.compacted {
			open = argsOpen
		}
	}
	f.FormatVariableDefinitionList(def.VariableDefinitions, open)
	f.FormatDirectiveList(def.Directives)

	if len(def.SelectionSet) != 0 {
		f.FormatSelectionSet(def.SelectionSet)
		f.WriteNewline()
	}
}

func (f *formatter) FormatDirectiveList(lists ast.DirectiveList) {
	if len(lists) == 0 {
		return
	}

	for _, dir := range lists {
		f.FormatDirective(dir)
	}
}

func (f *formatter) FormatDirective(dir *ast.Directive) {
	f.WritePunct(at).WriteWord(dir.Name)
	f.FormatArgumentList(dir.Arguments)
}

func (f *formatter) FormatArgumentList(lists ast.ArgumentList) {
	formatParenList(
		f,
		argsOpen,
		lists,
		// Arguments have no descriptions, so only comments can break the line.
		func(*ast.Argument) bool { return false },
		(*formatter).FormatArgument,
	)
}

func (f *formatter) FormatArgument(arg *ast.Argument) {
	f.FormatCommentGroup(arg.Comment)

	f.WriteWord(arg.Name).WritePunct(colon)
	f.WriteText(arg.Value.String())
}

func (f *formatter) FormatFragmentDefinitionList(lists ast.FragmentDefinitionList) {
	for _, def := range lists {
		f.FormatFragmentDefinition(def)
	}
}

func (f *formatter) FormatFragmentDefinition(def *ast.FragmentDefinition) {
	f.FormatCommentGroup(def.Comment)

	f.WriteDescription(def.Description)

	f.WriteWord("fragment").WriteWord(def.Name)
	f.FormatVariableDefinitionList(def.VariableDefinition, listOpen)
	f.WriteWord("on").WriteWord(def.TypeCondition)
	f.FormatDirectiveList(def.Directives)

	if len(def.SelectionSet) != 0 {
		f.FormatSelectionSet(def.SelectionSet)
		f.WriteNewline()
	}
}

func (f *formatter) FormatVariableDefinitionList(
	lists ast.VariableDefinitionList,
	open punct,
) {
	formatParenList(
		f,
		open,
		lists,
		func(def *ast.VariableDefinition) bool { return def.Description != "" },
		(*formatter).FormatVariableDefinition,
	)
}

func (f *formatter) FormatVariableDefinition(def *ast.VariableDefinition) {
	f.FormatCommentGroup(def.Comment)
	f.WriteDescription(def.Description)

	f.WritePunct(dollar).WriteWord(def.Variable).WritePunct(colon)
	f.FormatType(def.Type)

	if def.DefaultValue != nil {
		f.WriteWord("=")
		f.FormatValue(def.DefaultValue)
	}

	f.FormatDirectiveList(def.Directives)
}

// formatParenList prints items in parentheses, on one line separated by
// commas. An item that prints a newline cannot share a line, so then the
// list puts every item on its own indented line instead, without the
// commas, which are insignificant in GraphQL.
//
// A newline comes from a description or a comment. hasDescription
// reports whether an item has a description, which WriteDescription always
// ends with a newline. A comment can sit anywhere inside an item, so with
// comments on, the list prints each item to see. Values print through
// ast.Value.String, which quotes them onto one line, so nothing else breaks
// a list.
func formatParenList[T any](
	f *formatter,
	open punct,
	items []T,
	hasDescription func(T) bool,
	format func(*formatter, T),
) {
	if len(items) == 0 {
		return
	}

	multiline := slices.ContainsFunc(items, func(item T) bool {
		if !f.omitDescription && hasDescription(item) {
			return true
		}
		return f.emitComments &&
			f.printsNewline(func(probe *formatter) { format(probe, item) })
	})

	f.WritePunct(open)
	if multiline {
		f.WriteNewline().IncrementIndent()
		for _, item := range items {
			format(f, item)
			f.WriteNewline()
		}
		f.DecrementIndent()
	} else {
		for idx, item := range items {
			if idx > 0 {
				f.WritePunct(comma)
			}
			format(f, item)
		}
	}
	f.WritePunct(parenClose)
}

// printsNewline reports whether format writes a newline. It asks the
// printer itself, on a copy of f that discards its output, rather than
// guessing from the AST which comments get printed.
func (f *formatter) printsNewline(format func(*formatter)) bool {
	var seen newlineSeen
	probe := *f
	probe.writer = &seen
	format(&probe)
	return bool(seen)
}

// newlineSeen is a writer that records whether a newline was written.
// The formatter writes to it through WriteString, which needs no copy.
type newlineSeen bool

func (n *newlineSeen) WriteString(s string) (int, error) {
	if strings.Contains(s, "\n") {
		*n = true
	}
	return len(s), nil
}

func (n *newlineSeen) Write(p []byte) (int, error) {
	return n.WriteString(string(p))
}

func (f *formatter) FormatSelectionSet(sets ast.SelectionSet) {
	if len(sets) == 0 {
		return
	}

	f.WriteText("{").WriteNewline()
	f.IncrementIndent()

	for _, sel := range sets {
		f.FormatSelection(sel)
	}

	f.DecrementIndent()
	f.WriteText("}")
}

func (f *formatter) FormatSelection(selection ast.Selection) {
	switch v := selection.(type) {
	case *ast.Field:
		f.FormatField(v)

	case *ast.FragmentSpread:
		f.FormatFragmentSpread(v)

	case *ast.InlineFragment:
		f.FormatInlineFragment(v)

	default:
		panic(fmt.Errorf("unknown Selection type: %T", selection))
	}

	f.WriteNewline()
}

func (f *formatter) FormatField(field *ast.Field) {
	f.FormatCommentGroup(field.Comment)

	if field.Alias != "" && field.Alias != field.Name {
		f.WriteWord(field.Alias).WritePunct(colon)
	}
	f.WriteWord(field.Name)

	f.FormatArgumentList(field.Arguments)

	f.FormatDirectiveList(field.Directives)

	f.FormatSelectionSet(field.SelectionSet)
}

func (f *formatter) FormatFragmentSpread(spread *ast.FragmentSpread) {
	f.FormatCommentGroup(spread.Comment)

	if f.compacted {
		f.WritePunct(spreadGlued)
	} else {
		f.WriteWord("...")
	}
	f.WriteWord(spread.Name)

	f.FormatDirectiveList(spread.Directives)
}

func (f *formatter) FormatInlineFragment(inline *ast.InlineFragment) {
	f.FormatCommentGroup(inline.Comment)

	f.WriteWord("...")
	if inline.TypeCondition != "" {
		f.WriteWord("on").WriteWord(inline.TypeCondition)
	}

	f.FormatDirectiveList(inline.Directives)

	f.FormatSelectionSet(inline.SelectionSet)
}

func (f *formatter) FormatType(t *ast.Type) {
	f.WriteWord(t.String())
}

// FormatValue writes value on one line, apart from its comments, which
// formatParenList relies on to keep a list without comments on one line.
func (f *formatter) FormatValue(value *ast.Value) {
	f.FormatCommentGroup(value.Comment)

	f.WriteText(value.String())
}

func (f *formatter) FormatCommentGroup(group *ast.CommentGroup) {
	if !f.emitComments || group == nil {
		return
	}
	for _, comment := range group.List {
		f.FormatComment(comment)
	}
}

func (f *formatter) FormatComment(comment *ast.Comment) {
	if !f.emitComments || comment == nil {
		return
	}
	f.WritePunct(hash).WriteText(comment.Text()).WriteNewline()
}
