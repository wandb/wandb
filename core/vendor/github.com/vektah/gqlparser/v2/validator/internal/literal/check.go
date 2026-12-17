// Package literal checks GraphQL input value literals against the type each is given for. The
// ValuesOfCorrectType rule uses it for values in operations, and schema validation uses it for
// default values.
package literal

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/validator/core"
)

// Check reports, through addError, each part of value that does not coerce to typ. suggest adds
// "Did you mean" suggestions to the messages.
//
// Requires: typ is the type of the position value is given for, such as an argument's type.
// Ensures:  each offending literal is reported once, at its own position, and never because of
// a value inside it; variables are accepted, as they are checked against their definitions
// elsewhere; value is only read.
func Check(
	schema *ast.Schema,
	typ *ast.Type,
	value *ast.Value,
	suggest bool,
	addError core.AddErrFunc,
) {
	c := checker{schema: schema, suggest: suggest, addError: addError}
	c.check(typ, schema.Types[typ.Name()], value)
}

type checker struct {
	schema   *ast.Schema
	suggest  bool
	addError core.AddErrFunc
}

// check follows typ down through value, checking the values inside it before value itself.
//
// typ is the type of value's position and def its named type. A value standing in for a list
// keeps the list type, so that messages name the type of the position, as graphql-js does.
//
// The descent gives each value inside value the same type core.Walker's walkValue annotates it
// with for the other rules; a change to how one descends belongs in both.
func (c checker) check(typ *ast.Type, def *ast.Definition, value *ast.Value) {
	if def == nil {
		return // an undefined type, reported by other rules
	}

	switch value.Kind {
	case ast.ListValue:
		if typ.Elem != nil {
			for _, child := range value.Children {
				c.check(typ.Elem, def, child.Value)
			}
		}
	case ast.ObjectValue:
		for _, child := range value.Children {
			if field := def.Fields.ForName(child.Name); field != nil {
				c.check(field.Type, c.schema.Types[field.Type.Name()], child.Value)
			}
		}
	}

	c.checkValue(typ, def, value)
}

// checkValue checks value on its own; check has already checked the values inside it.
func (c checker) checkValue(typ *ast.Type, def *ast.Definition, value *ast.Value) {
	if value.Kind == ast.NullValue {
		if typ.NonNull {
			c.addError(
				core.Message(
					`Expected value of type "%s", found %s.`,
					typ.String(),
					value.String(),
				),
				core.At(value.Position),
			)
		}
		return
	}
	if value.Kind == ast.Variable {
		return
	}
	if def.Kind == ast.Scalar && !def.OneOf("Int", "Float", "String", "Boolean", "ID") {
		// A custom scalar decides for itself what it accepts, but ast.Value.Value still
		// converts the numbers inside the literal. A list at a list type is skipped: check
		// checks its items as scalars of their own.
		if value.Kind != ast.ListValue || typ.Elem == nil {
			c.checkNumbersConvert(typ, def, value)
		}
		return
	}

	switch value.Kind {
	case ast.ListValue:
		if typ.Elem == nil {
			c.unexpectedType(typ, def, value)
		}

	case ast.IntValue:
		// ast.Value.Value converts every integer literal to an int64, and ArgumentMap panics on
		// one that does not fit, so reject it for Int, Float and ID. Int is not limited to 32
		// bits, unlike graphql-js: servers such as gqlgen may map Int to a 64-bit type, and
		// variable values (see validator/vars.go) are accepted up to 64 bits too.
		if !def.OneOf("Int", "Float", "ID") {
			c.unexpectedType(typ, def, value)
		} else if _, err := strconv.ParseInt(value.Raw, 10, 64); err != nil {
			c.unexpectedType(typ, def, value)
		}

	case ast.FloatValue:
		// As for integers, reject a literal ast.Value.Value cannot convert.
		if _, err := strconv.ParseFloat(value.Raw, 64); err != nil || !def.OneOf("Float") {
			c.unexpectedType(typ, def, value)
		}

	case ast.StringValue, ast.BlockValue:
		if def.Kind == ast.Enum {
			c.addError(
				unexpectedTypeMessage(typ, def, value),
				c.suggestQuoted("Did you mean the enum value", value.Raw, enumValueNames(def)),
				core.At(value.Position),
			)
		} else if !def.OneOf("String", "ID") {
			c.unexpectedType(typ, def, value)
		}

	case ast.EnumValue:
		if def.Kind != ast.Enum {
			c.addError(
				unexpectedTypeMessage(typ, def, value),
				c.suggestUnquoted("Did you mean the enum value", value.Raw, enumValueNames(def)),
				core.At(value.Position),
			)
		} else if def.EnumValues.ForName(value.Raw) == nil {
			c.addError(
				core.Message(`Value "%s" does not exist in "%s" enum.`, value.String(), def.Name),
				c.suggestQuoted("Did you mean the enum value", value.Raw, enumValueNames(def)),
				core.At(value.Position),
			)
		}

	case ast.BooleanValue:
		if !def.OneOf("Boolean") {
			c.unexpectedType(typ, def, value)
		}

	case ast.ObjectValue:
		if def.Kind != ast.InputObject {
			c.unexpectedType(typ, def, value)
			return
		}
		c.checkInputObject(def, value)

	default:
		panic(fmt.Errorf("unhandled value kind %d", value.Kind))
	}
}

// checkInputObject checks an input object literal's own fields: required fields, @oneOf, and
// fields the type does not define.
func (c checker) checkInputObject(def *ast.Definition, value *ast.Value) {
	for _, field := range def.Fields {
		if field.Type.NonNull && field.DefaultValue == nil &&
			value.Children.ForName(field.Name) == nil {
			c.addError(
				core.Message(
					`Field "%s.%s" of required type "%s" was not provided.`,
					def.Name,
					field.Name,
					field.Type.String(),
				),
				core.At(value.Position),
			)
		}
	}

	if def.Directives.ForName("oneOf") != nil {
		if len(value.Children) != 1 {
			c.addError(
				core.Message(`OneOf Input Object "%s" must specify exactly one key.`, def.Name),
				core.At(value.Position),
			)
		} else if child := value.Children[0]; child.Value == nil ||
			child.Value.Kind == ast.NullValue {
			c.addError(
				core.Message(`Field "%s.%s" must be non-null.`, def.Name, child.Name),
				core.At(value.Position),
			)
		}
	}

	for _, child := range value.Children {
		if def.Fields.ForName(child.Name) == nil {
			var names []string
			for _, defined := range def.Fields {
				names = append(names, defined.Name)
			}
			c.addError(
				core.Message(`Field "%s" is not defined by type "%s".`, child.Name, def.Name),
				c.suggestQuoted("Did you mean", child.Name, names),
				core.At(child.Position),
			)
		}
	}
}

// checkNumbersConvert reports each number in value, at any depth, that ast.Value.Value cannot
// convert to an int64 or a float64; ArgumentMap panics on such a number.
func (c checker) checkNumbersConvert(typ *ast.Type, def *ast.Definition, value *ast.Value) {
	var err error
	switch value.Kind {
	case ast.IntValue:
		_, err = strconv.ParseInt(value.Raw, 10, 64)
	case ast.FloatValue:
		_, err = strconv.ParseFloat(value.Raw, 64)
	}
	if err != nil {
		c.unexpectedType(typ, def, value)
	}
	for _, child := range value.Children {
		c.checkNumbersConvert(typ, def, child.Value)
	}
}

func (c checker) unexpectedType(typ *ast.Type, def *ast.Definition, value *ast.Value) {
	c.addError(unexpectedTypeMessage(typ, def, value), core.At(value.Position))
}

func (c checker) suggestQuoted(prefix, typed string, names []string) core.ErrorOption {
	if !c.suggest {
		return func(*gqlerror.Error) {}
	}
	return core.SuggestListQuoted(prefix, typed, names)
}

func (c checker) suggestUnquoted(prefix, typed string, names []string) core.ErrorOption {
	if !c.suggest {
		return func(*gqlerror.Error) {}
	}
	return core.SuggestListUnquoted(prefix, typed, names)
}

func enumValueNames(def *ast.Definition) []string {
	var names []string
	for _, value := range def.EnumValues {
		names = append(names, value.Name)
	}
	return names
}

// unexpectedTypeMessage names the scalar or enum, as graphql-js does, so that a list or non-null
// position reads the same as a plain one; other types are named with their wrappers.
func unexpectedTypeMessage(typ *ast.Type, def *ast.Definition, value *ast.Value) core.ErrorOption {
	switch def.Name {
	case "Int":
		if _, err := strconv.ParseInt(value.Raw, 10, 32); errors.Is(err, strconv.ErrRange) {
			return core.Message(
				`Int cannot represent non 32-bit signed integer value: %s`,
				value.String(),
			)
		}
		return core.Message(`Int cannot represent non-integer value: %s`, value.String())
	case "String":
		return core.Message(`String cannot represent a non string value: %s`, value.String())
	case "Boolean":
		return core.Message(`Boolean cannot represent a non boolean value: %s`, value.String())
	case "Float":
		return core.Message(`Float cannot represent non numeric value: %s`, value.String())
	case "ID":
		return core.Message(
			`ID cannot represent a non-string and non-integer value: %s`,
			value.String(),
		)
	}
	if def.Kind == ast.Enum {
		return core.Message(
			`Enum "%s" cannot represent non-enum value: %s.`,
			def.Name,
			value.String(),
		)
	}
	return core.Message(`Expected value of type "%s", found %s.`, typ.String(), value.String())
}
