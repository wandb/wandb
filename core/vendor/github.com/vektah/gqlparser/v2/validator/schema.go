package validator

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	. "github.com/vektah/gqlparser/v2/ast" //nolint:staticcheck // bad, yeah
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator/core"
	"github.com/vektah/gqlparser/v2/validator/internal/literal"
)

func LoadSchema(inputs ...*Source) (*Schema, error) {
	sd, err := parser.ParseSchemas(inputs...)
	if err != nil {
		return nil, gqlerror.WrapIfUnwrapped(err)
	}
	return ValidateSchemaDocument(sd)
}

func ValidateSchemaDocument(sd *SchemaDocument) (*Schema, error) {
	schema := Schema{
		Types:         map[string]*Definition{},
		Directives:    map[string]*DirectiveDefinition{},
		PossibleTypes: map[string][]*Definition{},
		Implements:    map[string][]*Definition{},
	}

	for i, def := range sd.Definitions {
		if schema.Types[def.Name] != nil {
			return nil, gqlerror.ErrorPosf(def.Position, "Cannot redeclare type %s.", def.Name)
		}
		schema.Types[def.Name] = sd.Definitions[i]
	}

	defs := append(DefinitionList{}, sd.Definitions...)

	for _, ext := range sd.Extensions {
		def := schema.Types[ext.Name]
		if def == nil {
			schema.Types[ext.Name] = &Definition{
				Kind:     ext.Kind,
				Name:     ext.Name,
				Position: ext.Position,
			}
			def = schema.Types[ext.Name]
			defs = append(defs, def)
		}

		if def.Kind != ext.Kind {
			return nil, gqlerror.ErrorPosf(
				ext.Position,
				"Cannot extend type %s because the base type is a %s, not %s.",
				ext.Name,
				def.Kind,
				ext.Kind,
			)
		}

		def.Directives = append(def.Directives, ext.Directives...)
		def.Interfaces = append(def.Interfaces, ext.Interfaces...)
		def.Fields = append(def.Fields, ext.Fields...)
		def.Types = append(def.Types, ext.Types...)
		def.TypePositions = append(def.TypePositions, ext.TypePositions...)
		def.EnumValues = append(def.EnumValues, ext.EnumValues...)
	}

	for _, def := range defs {
		switch def.Kind {
		case Union:
			for _, t := range def.Types {
				schema.AddPossibleType(def.Name, schema.Types[t])
				schema.AddImplements(t, def)
			}
		case InputObject, Object:
			for _, intf := range def.Interfaces {
				schema.AddPossibleType(intf, def)
				schema.AddImplements(def.Name, schema.Types[intf])
			}
			schema.AddPossibleType(def.Name, def)
		case Interface:
			for _, intf := range def.Interfaces {
				schema.AddPossibleType(intf, def)
				schema.AddImplements(def.Name, schema.Types[intf])
			}
		}
	}

	for i, dir := range sd.Directives {
		if schema.Directives[dir.Name] != nil {
			// While the spec says SDL must not (§3.5) explicitly define builtin
			// scalars, it may (§3.13) define builtin directives. Here we check for
			// that, and reject doubly-defined directives otherwise.
			//
			// In principle here we might want to validate that the directives
			// are the same. But they might not be, if the server has an older
			// spec than we do. (Plus, validating this is a lot of work.) So we
			// just keep the last one we saw. That's an arbitrary choice, but in
			// theory the only way it fails is if the server is using features
			// newer than this version of gqlparser, in which case they're in
			// trouble anyway.
			//
			// The check is by name, not by source, so a schema loaded without
			// the prelude may also declare a builtin directive twice.
			if !isPreludeDirective(dir.Name) {
				return nil, gqlerror.ErrorPosf(
					dir.Position,
					"Cannot redeclare directive %s.",
					dir.Name,
				)
			}
		}
		schema.Directives[dir.Name] = sd.Directives[i]
	}

	for _, ext := range sd.DirectiveExtensions {
		def := schema.Directives[ext.Name]
		if def == nil {
			return nil, gqlerror.ErrorPosf(
				ext.Position,
				"Cannot extend directive @%s because it is not defined.",
				ext.Name,
			)
		}
		def.Directives = append(def.Directives, ext.Directives...)
	}

	if len(sd.Schema) > 1 {
		return nil, gqlerror.ErrorPosf(
			sd.Schema[1].Position,
			"Cannot have multiple schema entry points, consider schema extensions instead.",
		)
	}

	// Each root operation type may be specified once across the schema
	// definition and all of its extensions. The recorded position is where
	// root type errors are reported.
	rootPositions := map[Operation]*Position{}

	if len(sd.Schema) == 1 {
		schema.Description = sd.Schema[0].Description
		for _, entrypoint := range sd.Schema[0].OperationTypes {
			if _, ok := rootPositions[entrypoint.Operation]; ok {
				return nil, gqlerror.ErrorPosf(
					entrypoint.Position,
					"There can be only one %s type in schema.",
					entrypoint.Operation,
				)
			}
			rootPositions[entrypoint.Operation] = entrypoint.Position
			def := schema.Types[entrypoint.Type]
			if def == nil {
				return nil, gqlerror.ErrorPosf(
					entrypoint.Position,
					"Schema root %s refers to a type %s that does not exist.",
					entrypoint.Operation,
					entrypoint.Type,
				)
			}
			switch entrypoint.Operation {
			case Query:
				schema.Query = def
			case Mutation:
				schema.Mutation = def
			case Subscription:
				schema.Subscription = def
			}
		}
		if err := validateDirectives(
			&schema,
			sd.Schema[0].Directives,
			LocationSchema,
			nil,
			true,
		); err != nil {
			return nil, err
		}
		schema.SchemaDirectives = append(schema.SchemaDirectives, sd.Schema[0].Directives...)
	}

	for _, ext := range sd.SchemaExtension {
		for _, entrypoint := range ext.OperationTypes {
			if _, ok := rootPositions[entrypoint.Operation]; ok {
				return nil, gqlerror.ErrorPosf(
					entrypoint.Position,
					"There can be only one %s type in schema.",
					entrypoint.Operation,
				)
			}
			rootPositions[entrypoint.Operation] = entrypoint.Position
			def := schema.Types[entrypoint.Type]
			if def == nil {
				return nil, gqlerror.ErrorPosf(
					entrypoint.Position,
					"Schema root %s refers to a type %s that does not exist.",
					entrypoint.Operation,
					entrypoint.Type,
				)
			}
			switch entrypoint.Operation {
			case Query:
				schema.Query = def
			case Mutation:
				schema.Mutation = def
			case Subscription:
				schema.Subscription = def
			}
		}
		if err := validateDirectives(
			&schema,
			ext.Directives,
			LocationSchema,
			nil,
			true,
		); err != nil {
			return nil, err
		}
		schema.SchemaDirectives = append(schema.SchemaDirectives, ext.Directives...)
	}

	if err := validateTypeDefinitions(&schema); err != nil {
		return nil, err
	}

	if err := validateInputObjectCircularRefs(&schema); err != nil {
		return nil, err
	}

	if err := validateDirectiveDefinitions(&schema); err != nil {
		return nil, err
	}

	// Inferred root operation type names should be performed only when a `schema` directive is
	// **not** provided, when it is, `Mutation` and `Subscription` becomes valid types and are not
	// assigned as a root operation on the schema.
	if len(sd.Schema) == 0 {
		if schema.Query == nil && schema.Types["Query"] != nil {
			schema.Query = schema.Types["Query"]
		}

		if schema.Mutation == nil && schema.Types["Mutation"] != nil {
			schema.Mutation = schema.Types["Mutation"]
		}

		if schema.Subscription == nil && schema.Types["Subscription"] != nil {
			schema.Subscription = schema.Types["Subscription"]
		}
	}

	// Checked after inference so that explicit and inferred roots obey the
	// same rule.
	if err := validateRootOperationTypes(&schema, rootPositions); err != nil {
		return nil, err
	}

	if schema.Query != nil {
		schema.Query.Fields = append(schema.Query.Fields, QueryIntrospectionFields()...)
	}

	return &schema, nil
}

// validateRootOperationTypes rejects any root operation type that is not an
// object type. Errors are reported at the root's entry in the schema
// definition or extension, or at the type itself when the root was inferred
// by name. Messages match graphql-js.
// https://spec.graphql.org/October2021/#sec-Root-Operation-Types
func validateRootOperationTypes(
	schema *Schema,
	rootPositions map[Operation]*Position,
) *gqlerror.Error {
	roots := []struct {
		op      Operation
		def     *Definition
		message string
	}{
		{Query, schema.Query, "Query root type must be Object type, it cannot be %s."},
		{
			Mutation,
			schema.Mutation,
			"Mutation root type must be Object type if provided, it cannot be %s.",
		},
		{
			Subscription,
			schema.Subscription,
			"Subscription root type must be Object type if provided, it cannot be %s.",
		},
	}
	for _, root := range roots {
		if root.def == nil || root.def.Kind == Object {
			continue
		}
		pos, ok := rootPositions[root.op]
		if !ok {
			pos = root.def.Position
		}
		return gqlerror.ErrorPosf(pos, root.message, root.def.Name)
	}
	return nil
}

func validateTypeDefinitions(schema *Schema) *gqlerror.Error {
	types := make([]string, 0, len(schema.Types))
	for typ := range schema.Types {
		types = append(types, typ)
	}
	sort.Strings(types)
	for _, typ := range types {
		err := validateDefinition(schema, schema.Types[typ])
		if err != nil {
			return err
		}
	}
	return nil
}

// validateInputObjectCircularRefs rejects input object cycles of non-null fields.
// https://spec.graphql.org/October2021/#sec-Input-Objects.Circular-References
func validateInputObjectCircularRefs(schema *Schema) *gqlerror.Error {
	types := make([]string, 0, len(schema.Types))
	for typ := range schema.Types {
		types = append(types, typ)
	}
	sort.Strings(types)

	// A type still on fieldPath means a cycle. A visited type was already checked.
	visited := make(map[string]bool, len(schema.Types))
	fieldPath := make([]*FieldDefinition, 0, len(schema.Types))
	fieldPathIndexByTypeName := make(map[string]int, len(schema.Types))

	var detectCycle func(def *Definition) *gqlerror.Error
	detectCycle = func(def *Definition) *gqlerror.Error {
		if visited[def.Name] {
			return nil
		}
		visited[def.Name] = true
		fieldPathIndexByTypeName[def.Name] = len(fieldPath)

		for _, field := range def.Fields {
			// A nullable field or any list breaks the chain.
			if !field.Type.NonNull || field.Type.NamedType == "" {
				continue
			}
			fieldType := schema.Types[field.Type.NamedType]
			if fieldType == nil || fieldType.Kind != InputObject {
				continue
			}

			fieldPath = append(fieldPath, field)
			if cycleIndex, ok := fieldPathIndexByTypeName[fieldType.Name]; ok {
				cyclePath := fieldPath[cycleIndex:]
				fieldNames := make([]string, len(cyclePath))
				for i, cycleField := range cyclePath {
					fieldNames[i] = cycleField.Name
				}
				return gqlerror.ErrorPosf(
					cyclePath[0].Position,
					"Cannot reference Input Object %s within itself through "+
						"a series of non-null fields: %s.",
					strconv.Quote(fieldType.Name),
					strconv.Quote(strings.Join(fieldNames, ".")),
				)
			}
			if err := detectCycle(fieldType); err != nil {
				return err
			}
			fieldPath = fieldPath[:len(fieldPath)-1]
		}

		delete(fieldPathIndexByTypeName, def.Name)
		return nil
	}

	for _, typ := range types {
		def := schema.Types[typ]
		if def.Kind != InputObject {
			continue
		}
		if err := detectCycle(def); err != nil {
			return err
		}
	}
	return nil
}

func validateDirectiveDefinitions(schema *Schema) *gqlerror.Error {
	directives := make([]string, 0, len(schema.Directives))
	for directive := range schema.Directives {
		directives = append(directives, directive)
	}
	sort.Strings(directives)
	for _, directive := range directives {
		err := validateDirective(schema, schema.Directives[directive])
		if err != nil {
			return err
		}
	}
	return nil
}

func validateDirective(schema *Schema, def *DirectiveDefinition) *gqlerror.Error {
	if err := validateName(def.Position, def.Name); err != nil {
		// now, GraphQL spec doesn't have reserved directive name
		return err
	}
	if dup := duplicateArg(def.Arguments); dup != nil {
		return gqlerror.ErrorPosf(
			dup.Position,
			"Argument @%s(%s:) can only be defined once.",
			def.Name,
			dup.Name,
		)
	}
	// def.Directives includes those of its extensions; see singleLocation.
	if err := validateDirectives(
		schema,
		def.Directives,
		LocationDirectiveDefinition,
		def,
		true,
	); err != nil {
		return err
	}

	return validateArgs(schema, defaultOwner{directive: def.Name}, def.Arguments, def)
}

func validateDefinition(schema *Schema, def *Definition) *gqlerror.Error {
	for _, field := range def.Fields {
		if err := validateName(field.Position, field.Name); err != nil {
			// now, GraphQL spec doesn't have reserved field name
			return err
		}
		if err := validateTypeRef(schema, field.Type); err != nil {
			return err
		}
		if err := validateInputFieldNames(field.DefaultValue); err != nil {
			return err
		}
		if err := validateDefaultValue(
			schema,
			defaultOwner{typeName: def.Name, field: field.Name},
			field.Type,
			field.DefaultValue,
		); err != nil {
			return err
		}
		if dup := duplicateArg(field.Arguments); dup != nil {
			return gqlerror.ErrorPosf(
				dup.Position,
				"Argument %s.%s(%s:) can only be defined once.",
				def.Name,
				field.Name,
				dup.Name,
			)
		}
		if err := validateArgs(
			schema,
			defaultOwner{typeName: def.Name, field: field.Name},
			field.Arguments,
			nil,
		); err != nil {
			return err
		}
		wantDirLocation := LocationFieldDefinition
		if def.Kind == InputObject {
			wantDirLocation = LocationInputFieldDefinition
		}
		if err := validateDirectives(
			schema,
			field.Directives,
			wantDirLocation,
			nil,
			true,
		); err != nil {
			return err
		}
	}

	for _, typ := range def.Types {
		typDef := schema.Types[typ]
		if typDef == nil {
			return gqlerror.ErrorPosf(def.Position, "Undefined type %s.", strconv.Quote(typ))
		}
		if !isValidKind(typDef.Kind, Object) {
			return gqlerror.ErrorPosf(
				def.Position,
				"%s type %s must be %s.",
				def.Kind,
				strconv.Quote(typ),
				kindList(Object),
			)
		}
	}

	for i, intf := range def.Interfaces {
		if slices.Contains(def.Interfaces[:i], intf) {
			return gqlerror.ErrorPosf(
				def.Position,
				"Type %s can only implement %s once.",
				def.Name,
				intf,
			)
		}
		if err := validateImplements(schema, def, intf); err != nil {
			return err
		}
	}

	switch def.Kind {
	case Object, Interface:
		if len(def.Fields) == 0 {
			return gqlerror.WrapPos(
				def.Position,
				&EmptyDefinitionError{
					Definition: def,
				},
			)
		}
		for _, field := range def.Fields {
			if typ, ok := schema.Types[field.Type.Name()]; ok {
				if !isValidKind(typ.Kind, Scalar, Object, Interface, Union, Enum) {
					return gqlerror.ErrorPosf(
						field.Position,
						"%s %s: field must be one of %s.",
						def.Kind,
						def.Name,
						kindList(Scalar, Object, Interface, Union, Enum),
					)
				}
			}
		}
	case Enum:
		if len(def.EnumValues) == 0 {
			return gqlerror.WrapPos(
				def.Position,
				&EmptyDefinitionError{
					Definition: def,
				},
			)
		}
		for _, value := range def.EnumValues {
			if err := validateName(value.Position, value.Name); err != nil {
				return err
			}
			switch value.Name {
			case "true", "false", "null":
				return gqlerror.ErrorPosf(
					value.Position,
					"%s %s: non-enum value %s.",
					def.Kind,
					def.Name,
					value.Name,
				)
			}
			if err := validateDirectives(
				schema,
				value.Directives,
				LocationEnumValue,
				nil,
				true,
			); err != nil {
				return err
			}
		}
	case InputObject:
		if len(def.Fields) == 0 {
			return gqlerror.WrapPos(
				def.Position,
				&EmptyDefinitionError{
					Definition: def,
				},
			)
		}
		for _, field := range def.Fields {
			if typ, ok := schema.Types[field.Type.Name()]; ok {
				if !isValidKind(typ.Kind, Scalar, Enum, InputObject) {
					return gqlerror.ErrorPosf(
						field.Position,
						"%s %s: field must be one of %s.",
						typ.Kind,
						field.Name,
						kindList(Scalar, Enum, InputObject),
					)
				}
			}
			// A required input field must always be set, so it can't be deprecated.
			// https://spec.graphql.org/September2025/#sec--deprecated
			if field.Type.NonNull && field.DefaultValue == nil {
				if dir := field.Directives.ForName("deprecated"); dir != nil {
					return gqlerror.ErrorPosf(
						dir.Position,
						"Required input field %s.%s cannot be deprecated.",
						def.Name,
						field.Name,
					)
				}
			}
		}
		// A oneOf value sets exactly one field, so no field can be required or defaulted.
		// https://spec.graphql.org/September2025/#sec-Input-Objects.Type-Validation
		if def.Directives.ForName("oneOf") != nil {
			for _, field := range def.Fields {
				if field.Type.NonNull {
					return gqlerror.ErrorPosf(
						field.Type.Position,
						"OneOf input field %s.%s must be nullable.",
						def.Name,
						field.Name,
					)
				}
				if field.DefaultValue != nil {
					return gqlerror.ErrorPosf(
						field.Position,
						"OneOf input field %s.%s cannot have a default value.",
						def.Name,
						field.Name,
					)
				}
			}
		}
	case Union:
		if len(def.Types) == 0 {
			return gqlerror.WrapPos(
				def.Position,
				&EmptyDefinitionError{
					Definition: def,
				},
			)
		}
	}

	for idx, field1 := range def.Fields {
		for _, field2 := range def.Fields[idx+1:] {
			if field1.Name == field2.Name {
				return gqlerror.ErrorPosf(
					field2.Position,
					"Field %s.%s can only be defined once.",
					def.Name,
					field2.Name,
				)
			}
		}
	}

	for idx, value1 := range def.EnumValues {
		for _, value2 := range def.EnumValues[idx+1:] {
			if value1.Name == value2.Name {
				return gqlerror.ErrorPosf(
					value2.Position,
					"Enum value %s.%s can only be defined once.",
					def.Name,
					value2.Name,
				)
			}
		}
	}

	// Reject duplicate union member types, pointing at the duplicate member's
	// position when it is known. TypePositions is parallel to Types (populated by
	// the parser); when it is absent or not aligned, fall back to the
	// definition's own position.
	memberPosAligned := len(def.TypePositions) == len(def.Types)
	for i, typ1 := range def.Types {
		for j := i + 1; j < len(def.Types); j++ {
			if typ1 != def.Types[j] {
				continue
			}
			pos := def.Position
			if memberPosAligned && def.TypePositions[j] != nil {
				pos = def.TypePositions[j]
			}
			return gqlerror.ErrorPosf(
				pos,
				"Union type %s can only include type %s once.",
				def.Name,
				def.Types[j],
			)
		}
	}

	if !def.BuiltIn {
		// GraphQL spec has reserved type names a lot!
		err := validateName(def.Position, def.Name)
		if err != nil {
			return err
		}
	}

	// def.Directives is merged across the base definition and all extensions,
	// which are distinct locations, so uniqueness is not enforced here.
	return validateDirectives(schema, def.Directives, DirectiveLocation(def.Kind), nil, false)
}

func validateTypeRef(schema *Schema, typ *Type) *gqlerror.Error {
	if schema.Types[typ.Name()] == nil {
		// Point at the name itself, not the list brackets around it, like graphql-js.
		named := typ
		for named.Elem != nil {
			named = named.Elem
		}
		return gqlerror.ErrorPosf(named.Position, "Undefined type %s.", typ.Name())
	}
	return nil
}

// duplicateArg returns the first argument whose name repeats an earlier one in
// args, or nil if every name is unique. Callers build the error message only on
// a hit, so the common no-duplicate path does not allocate.
func duplicateArg(args ArgumentDefinitionList) *ArgumentDefinition {
	for idx, arg1 := range args {
		for _, arg2 := range args[idx+1:] {
			if arg1.Name == arg2.Name {
				return arg2
			}
		}
	}
	return nil
}

func validateArgs(
	schema *Schema,
	owner defaultOwner,
	args ArgumentDefinitionList,
	currentDirective *DirectiveDefinition,
) *gqlerror.Error {
	for _, arg := range args {
		if err := validateName(arg.Position, arg.Name); err != nil {
			// now, GraphQL spec doesn't have reserved argument name
			return err
		}
		if err := validateTypeRef(schema, arg.Type); err != nil {
			return err
		}
		if err := validateInputFieldNames(arg.DefaultValue); err != nil {
			return err
		}
		argOwner := owner
		argOwner.arg = arg.Name
		if err := validateDefaultValue(
			schema,
			argOwner,
			arg.Type,
			arg.DefaultValue,
		); err != nil {
			return err
		}
		def := schema.Types[arg.Type.Name()]
		if !def.IsInputType() {
			return gqlerror.ErrorPosf(
				arg.Position,
				"cannot use %s as argument %s because %s is not a valid input type",
				arg.Type.String(),
				arg.Name,
				def.Kind,
			)
		}
		if err := validateDirectives(
			schema,
			arg.Directives,
			LocationArgumentDefinition,
			currentDirective,
			true,
		); err != nil {
			return err
		}
		// A required argument must always be passed, so it can't be deprecated.
		// https://spec.graphql.org/September2025/#sec--deprecated
		if arg.Type.NonNull && arg.DefaultValue == nil {
			if dir := arg.Directives.ForName("deprecated"); dir != nil {
				return gqlerror.ErrorPosf(
					dir.Position,
					"Required argument %s cannot be deprecated.",
					argOwner,
				)
			}
		}
	}
	return nil
}

func validateDirectives(
	schema *Schema,
	dirs DirectiveList,
	location DirectiveLocation,
	currentDirective *DirectiveDefinition,
	// singleLocation enables the non-repeatable check. It is true when dirs
	// come from a single authored location (one field, enum value, argument,
	// or schema/extension node). A type's own directives are merged across its
	// base definition and every extension (see the def.Directives append in
	// ValidateSchemaDocument), which the spec treats as distinct locations, so
	// the check is skipped for that merged list to avoid rejecting a directive
	// used once per location. A directive definition's merged list is the
	// exception: it is checked, matching graphql-js, so a non-repeatable
	// directive may appear once across the definition and its extensions.
	singleLocation bool,
) *gqlerror.Error {
	seen := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		if err := validateName(dir.Position, dir.Name); err != nil {
			// now, GraphQL spec doesn't have reserved directive name
			return err
		}
		if currentDirective != nil && dir.Name == currentDirective.Name {
			return gqlerror.ErrorPosf(
				dir.Position,
				"Directive %s cannot refer to itself.",
				currentDirective.Name,
			)
		}
		dirDefinition := schema.Directives[dir.Name]
		if dirDefinition == nil {
			return gqlerror.ErrorPosf(dir.Position, "Undefined directive %s.", dir.Name)
		}
		if singleLocation {
			if seen[dir.Name] && !dirDefinition.IsRepeatable {
				return gqlerror.ErrorPosf(
					dir.Position,
					"The directive %s can only be used once at this location.",
					dir.Name,
				)
			}
			seen[dir.Name] = true
		}
		validKind := slices.Contains(dirDefinition.Locations, location)
		if !validKind {
			return gqlerror.ErrorPosf(
				dir.Position,
				"Directive %s is not applicable on %s.",
				dir.Name,
				location,
			)
		}
		for i, arg := range dir.Arguments {
			if dirDefinition.Arguments.ForName(arg.Name) == nil {
				return gqlerror.ErrorPosf(
					arg.Position,
					"Undefined argument %s for directive %s.",
					arg.Name,
					dir.Name,
				)
			}
			if dir.Arguments[:i].ForName(arg.Name) != nil {
				return gqlerror.ErrorPosf(
					arg.Position,
					"There can be only one argument named %s.",
					arg.Name,
				)
			}
		}
		for _, schemaArg := range dirDefinition.Arguments {
			if schemaArg.Type.NonNull && schemaArg.DefaultValue == nil {
				if arg := dir.Arguments.ForName(
					schemaArg.Name,
				); arg == nil ||
					arg.Value.Kind == NullValue {
					return gqlerror.ErrorPosf(
						dir.Position,
						"Argument %s for directive %s cannot be null.",
						schemaArg.Name,
						dir.Name,
					)
				}
			}
		}
		// Last, so argument-set errors are reported first.
		for _, arg := range dir.Arguments {
			if err := validateInputFieldNames(arg.Value); err != nil {
				return err
			}
		}
		dir.Definition = dirDefinition
	}
	return nil
}

// validateInputFieldNames rejects an input object that sets the same field
// more than once, anywhere within value.
//
// It uses a map because a literal's field count is unbounded, so rescanning
// would be quadratic.
func validateInputFieldNames(value *Value) *gqlerror.Error {
	if value == nil {
		return nil
	}
	var seen map[string]struct{}
	if value.Kind == ObjectValue && len(value.Children) > 1 {
		seen = make(map[string]struct{}, len(value.Children))
	}
	for _, child := range value.Children {
		if seen != nil {
			if _, dup := seen[child.Name]; dup {
				return gqlerror.ErrorPosf(
					child.Position,
					`There can be only one input field named "%s".`,
					child.Name,
				)
			}
			seen[child.Name] = struct{}{}
		}
		if err := validateInputFieldNames(child.Value); err != nil {
			return err
		}
	}
	return nil
}

// defaultOwner names the input field or argument a default value belongs to. It is a value
// rather than a string so that the name is only built when a default is invalid.
type defaultOwner struct {
	typeName  string // type that declares field; "" for a directive argument
	field     string // the input field, or the field the argument belongs to
	directive string // directive the argument belongs to; "" otherwise
	arg       string // argument name; "" for an input field
}

// String formats the owner as graphql-js does: "Bar.value" for an input field,
// "Query.f(arg:)" for a field argument and "@bar(arg:)" for a directive argument.
func (o defaultOwner) String() string {
	var name string
	if o.directive != "" {
		name = "@" + o.directive
	} else {
		name = o.typeName + "." + o.field
	}
	if o.arg != "" {
		name += "(" + o.arg + ":)"
	}
	return name
}

// validateDefaultValue checks a schema default value with the same literal checks the
// ValuesOfCorrectType rule applies to values in operations, so a default is held to the same
// input coercion rules as a value a client sends.
//
// Requires: typ names a defined type; validateTypeRef has already run.
// Ensures:  returns nil when value is nil, valid, or typed by something other than an input type
// (validateArgs and validateDefinition report those); otherwise the first error, at the
// offending value and prefixed with "<owner> has invalid default value: ". value is only read.
func validateDefaultValue(
	schema *Schema,
	owner defaultOwner,
	typ *Type,
	value *Value,
) *gqlerror.Error {
	if value == nil {
		return nil
	}
	def := schema.Types[typ.Name()]
	if !def.IsInputType() {
		return nil
	}

	// Schema validation stops at the first error, so later ones are not kept. graphql-js 17
	// suggests enum values and field names for defaults as it does for operations.
	const suggest = true
	var first *gqlerror.Error
	literal.Check(schema, typ, value, suggest, func(options ...core.ErrorOption) {
		if first != nil {
			return
		}
		first = &gqlerror.Error{}
		for _, o := range options {
			o(first)
		}
	})
	if first == nil {
		return nil
	}

	first.Message = owner.String() + " has invalid default value: " + first.Message
	return first
}

func validateImplements(schema *Schema, def *Definition, intfName string) *gqlerror.Error {
	// see validation rules at the bottom of
	// https://spec.graphql.org/September2025/#sec-Objects
	intf := schema.Types[intfName]
	if intf == nil {
		return gqlerror.ErrorPosf(def.Position, "Undefined type %s.", strconv.Quote(intfName))
	}
	if intf.Kind != Interface {
		return gqlerror.ErrorPosf(
			def.Position,
			"%s is a non interface type %s.",
			strconv.Quote(intfName),
			intf.Kind,
		)
	}
	// validateTypeImplementsAncestors can't catch this: def is trivially in
	// its own implements list, so the transitive check passes.
	if intf.Name == def.Name {
		return gqlerror.ErrorPosf(def.Position,
			`Type %s cannot implement itself because it would create a circular reference.`,
			def.Name,
		)
	}
	for _, requiredField := range intf.Fields {
		foundField := def.Fields.ForName(requiredField.Name)
		if foundField == nil {
			return gqlerror.ErrorPosf(def.Position,
				`For %s to implement %s it must have a field called %s.`,
				def.Name, intf.Name, requiredField.Name,
			)
		}

		if !isCovariant(schema, requiredField.Type, foundField.Type) {
			return gqlerror.ErrorPosf(foundField.Position,
				`For %s to implement %s the field %s must have type %s.`,
				def.Name, intf.Name, requiredField.Name, requiredField.Type.String(),
			)
		}

		for _, requiredArg := range requiredField.Arguments {
			foundArg := foundField.Arguments.ForName(requiredArg.Name)
			if foundArg == nil {
				return gqlerror.ErrorPosf(
					foundField.Position,
					`For %s to implement %s the field %s must have the same arguments but it is missing %s.`,
					def.Name,
					intf.Name,
					requiredField.Name,
					requiredArg.Name,
				)
			}

			if !isEqualType(requiredArg.Type, foundArg.Type) {
				return gqlerror.ErrorPosf(
					foundArg.Position,
					`For %s to implement %s the field %s must have the same arguments but %s has the wrong type.`,
					def.Name,
					intf.Name,
					requiredField.Name,
					requiredArg.Name,
				)
			}
		}
		for _, foundArgs := range foundField.Arguments {
			if requiredField.Arguments.ForName(foundArgs.Name) == nil && foundArgs.Type.NonNull &&
				foundArgs.DefaultValue == nil {
				return gqlerror.ErrorPosf(
					foundArgs.Position,
					`For %s to implement %s any additional arguments on %s must be optional or have a default value but %s is required.`,
					def.Name,
					intf.Name,
					foundField.Name,
					foundArgs.Name,
				)
			}
		}
		if foundField.Directives.ForName("deprecated") != nil &&
			requiredField.Directives.ForName("deprecated") == nil {
			return gqlerror.ErrorPosf(
				foundField.Position,
				`Field %s.%s is deprecated, but interface field %s.%s is not.`,
				def.Name, foundField.Name, intf.Name, requiredField.Name,
			)
		}
	}
	return validateTypeImplementsAncestors(schema, def, intfName)
}

// validateTypeImplementsAncestors
// https://github.com/graphql/graphql-js/blob/47bd8c8897c72d3efc17ecb1599a95cee6bac5e8/src/type/validate.ts#L428
func validateTypeImplementsAncestors(
	schema *Schema,
	def *Definition,
	intfName string,
) *gqlerror.Error {
	intf := schema.Types[intfName]
	if intf == nil {
		return gqlerror.ErrorPosf(def.Position, "Undefined type %s.", strconv.Quote(intfName))
	}
	for _, transitive := range intf.Interfaces {
		if !slices.Contains(def.Interfaces, transitive) {
			if transitive == def.Name {
				return gqlerror.ErrorPosf(def.Position,
					`Type %s cannot implement %s because it would create a circular reference.`,
					def.Name, intfName,
				)
			}
			return gqlerror.ErrorPosf(def.Position,
				`Type %s must implement %s because it is implemented by %s.`,
				def.Name, transitive, intfName,
			)
		}
	}
	return nil
}

func isCovariant(schema *Schema, required, actual *Type) bool {
	if required.NonNull && !actual.NonNull {
		return false
	}

	if required.NamedType != "" {
		if required.NamedType == actual.NamedType {
			return true
		}
		for _, pt := range schema.PossibleTypes[required.NamedType] {
			if pt.Name == actual.NamedType {
				return true
			}
		}
		return false
	}

	if required.Elem != nil && actual.Elem == nil {
		return false
	}

	return isCovariant(schema, required.Elem, actual.Elem)
}

// isEqualType reports whether a and b are the same type, including every list
// and non-null wrapper. Interface field arguments are invariant, so an
// implementation must use exactly the same type for each of them.
func isEqualType(a, b *Type) bool {
	if a.NonNull != b.NonNull || a.NamedType != b.NamedType {
		return false
	}
	if a.Elem == nil || b.Elem == nil {
		return a.Elem == nil && b.Elem == nil
	}
	return isEqualType(a.Elem, b.Elem)
}

func validateName(pos *Position, name string) *gqlerror.Error {
	if strings.HasPrefix(name, "__") {
		return gqlerror.ErrorPosf(
			pos,
			`Name "%s" must not begin with "__", which is reserved by GraphQL introspection.`,
			name,
		)
	}
	return nil
}

func isValidKind(kind DefinitionKind, valid ...DefinitionKind) bool {
	return slices.Contains(valid, kind)
}

func kindList(kinds ...DefinitionKind) string {
	s := make([]string, len(kinds))
	for i, k := range kinds {
		s[i] = string(k)
	}
	return strings.Join(s, ", ")
}
