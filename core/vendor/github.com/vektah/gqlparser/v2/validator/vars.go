package validator

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

//nolint:staticcheck // We do not care about capitalized error strings
var ErrUnexpectedType = errors.New("Unexpected Type")

// VariableValues coerces and validates variable values.
//
// The result is built from new values and variables is never modified. A list
// is returned as a []any and an input object as a map[string]any, whatever Go
// types the caller supplied, so that a coerced value always fits: a []string
// cannot hold the nested list that "a" becomes for [[String]], nor a
// []float64 the int64 a float ID becomes. Enum and scalar values, including
// custom scalars, are returned as given, except for that float ID.
func VariableValues(
	schema *ast.Schema,
	op *ast.OperationDefinition,
	variables map[string]any,
) (map[string]any, error) {
	coercedVars := map[string]any{}

	for _, v := range op.VariableDefinitions {
		path := ast.Path{ast.PathName("variable"), ast.PathName(v.Variable)}

		if !v.Definition.IsInputType() {
			return nil, gqlerror.ErrorPathf(path, "must an input type")
		}

		val, hasValue := variables[v.Variable]

		if !hasValue {
			if v.DefaultValue != nil {
				var err error
				val, err = v.DefaultValue.Value(nil)
				if err != nil {
					return nil, gqlerror.WrapPath(path, err)
				}
				hasValue = true
			} else if v.Type.NonNull {
				return nil, gqlerror.ErrorPathf(path, "must be defined")
			}
		}

		if !hasValue {
			continue
		}
		if val == nil {
			if v.Type.NonNull {
				return nil, gqlerror.ErrorPathf(path, "cannot be null")
			}
			coercedVars[v.Variable] = nil
			continue
		}

		rv := reflect.ValueOf(val)
		if jsonNumber, isJSONNumber := val.(json.Number); isJSONNumber {
			switch v.Type.NamedType {
			case "Int":
				n, err := jsonNumber.Int64()
				if err != nil {
					return nil, gqlerror.ErrorPathf(
						path,
						"cannot use value %d as %s",
						n,
						v.Type.NamedType,
					)
				}
				rv = reflect.ValueOf(n)
			case "Float":
				f, err := jsonNumber.Float64()
				if err != nil {
					return nil, gqlerror.ErrorPathf(
						path,
						"cannot use value %f as %s",
						f,
						v.Type.NamedType,
					)
				}
				rv = reflect.ValueOf(f)
			}
		}

		coerced, err := coerceVarType(schema, path, v.Type, rv)
		if err != nil {
			return nil, err
		}
		coercedVars[v.Variable] = coerced
	}
	return coercedVars, nil
}

// coerceVarType coerces a variable value, or a value nested in one, to typ.
//
// Requires: path locates val within the variables, for error messages.
// Ensures:  returns a new value that shares no list or input object with val,
// as VariableValues describes; a nil pointer or interface becomes an untyped
// nil; otherwise returns the first error found, located at its path.
func coerceVarType(
	schema *ast.Schema,
	path ast.Path,
	typ *ast.Type,
	val reflect.Value,
) (any, *gqlerror.Error) {
	if val.Kind() == reflect.Pointer || val.Kind() == reflect.Interface {
		val = val.Elem()
	}
	if !val.IsValid() {
		if typ.NonNull {
			return nil, gqlerror.ErrorPathf(path, "cannot be null")
		}
		return nil, nil
	}

	if typ.Elem != nil {
		if val.Kind() != reflect.Slice {
			// The spec coerces a value that is not a list to a list of one
			// item, which for a nested list type applies again to that item.
			item, err := coerceVarType(schema, append(path, ast.PathIndex(0)), typ.Elem, val)
			if err != nil {
				return nil, err
			}
			return []any{item}, nil
		}
		// One path for every item, rather than an append that allocates per
		// item. Reusing it is safe because the first error ends the loop.
		itemPath := make(ast.Path, len(path)+1)
		copy(itemPath, path)
		items := make([]any, val.Len())
		for i := range items {
			itemPath[len(path)] = ast.PathIndex(i)
			item, err := coerceVarType(schema, itemPath, typ.Elem, val.Index(i))
			if err != nil {
				return nil, err
			}
			items[i] = item
		}
		return items, nil
	}

	def := schema.Types[typ.NamedType]
	if def == nil {
		panic(fmt.Errorf("missing def for %s", typ.NamedType))
	}
	switch def.Kind {
	case ast.Enum:
		return coerceEnum(path, def, val)
	case ast.Scalar:
		return coerceScalar(path, typ.NamedType, val)
	case ast.InputObject:
		return coerceInputObject(schema, path, def, val)
	default:
		panic(fmt.Errorf("unsupported type %s", def.Kind))
	}
}

func coerceEnum(path ast.Path, def *ast.Definition, val reflect.Value) (any, *gqlerror.Error) {
	// An enum variable is the value's name as a string (spec §3.9).
	// A json.Number is a JSON number, not a name.
	if val.Kind() != reflect.String || val.Type() == reflect.TypeFor[json.Number]() {
		return nil, gqlerror.ErrorPathf(path, "enums must be strings")
	}
	if def.EnumValues.ForName(val.String()) == nil {
		return nil, gqlerror.ErrorPathf(path, "%s is not a valid %s", val.String(), def.Name)
	}
	return val.Interface(), nil
}

func coerceScalar(path ast.Path, name string, val reflect.Value) (any, *gqlerror.Error) {
	kind := val.Kind()
	switch name {
	case "Int":
		switch kind {
		case reflect.Int, reflect.Int32, reflect.Int64:
			return val.Interface(), nil
		case reflect.Float32, reflect.Float64:
			// A JSON integer decoded into an `any` is a float64. Reject a
			// fractional one, as VariableValues does for a json.Number.
			if isWholeNumber(val.Float()) {
				return val.Interface(), nil
			}
		case reflect.String:
			if IsValidIntString(val, kind) {
				return val.Interface(), nil
			}
		}
	case "Float":
		if kind == reflect.Float32 || kind == reflect.Float64 || kind == reflect.Int ||
			kind == reflect.Int32 ||
			kind == reflect.Int64 ||
			IsValidFloatString(val, kind) {
			return val.Interface(), nil
		}
	case "String":
		if kind == reflect.String {
			return val.Interface(), nil
		}
	case "Boolean":
		if kind == reflect.Bool {
			return val.Interface(), nil
		}
	case "ID":
		switch kind {
		case reflect.Int, reflect.Int32, reflect.Int64, reflect.String:
			return val.Interface(), nil
		case reflect.Float32, reflect.Float64:
			return coerceFloatID(path, val)
		}
	default:
		// A custom scalar is opaque here, so its value is returned untouched.
		return val.Interface(), nil
	}
	return nil, gqlerror.ErrorPathf(path, "cannot use %s as %s", kind.String(), name)
}

func coerceInputObject(
	schema *ast.Schema,
	path ast.Path,
	def *ast.Definition,
	val reflect.Value,
) (any, *gqlerror.Error) {
	if val.Kind() != reflect.Map {
		return nil, gqlerror.ErrorPathf(path, "must be a %s, not a %s", def.Name, val.Kind())
	}

	fields := make(map[string]any, val.Len())
	for _, key := range val.MapKeys() {
		name := key.String()
		switch {
		case name == "__typename":
			fields[name] = val.MapIndex(key).Interface()
		case def.Fields.ForName(name) == nil:
			return nil, gqlerror.ErrorPathf(append(path, ast.PathName(name)), "unknown field")
		}
	}

	for _, fieldDef := range def.Fields {
		field := val.MapIndex(reflect.ValueOf(fieldDef.Name))
		if !field.IsValid() {
			if fieldDef.Type.NonNull && !hasValidDefault(fieldDef) {
				return nil, gqlerror.ErrorPathf(
					append(path, ast.PathName(fieldDef.Name)),
					"must be defined",
				)
			}
			continue
		}
		coerced, err := coerceVarType(
			schema,
			append(path, ast.PathName(fieldDef.Name)),
			fieldDef.Type,
			field,
		)
		if err != nil {
			return nil, err
		}
		fields[fieldDef.Name] = coerced
	}
	return fields, nil
}

// hasValidDefault reports whether fieldDef has a default value that parses.
// The default is not added to the coerced object: a missing field stays missing.
func hasValidDefault(fieldDef *ast.FieldDefinition) bool {
	if fieldDef.DefaultValue == nil {
		return false
	}
	_, err := fieldDef.DefaultValue.Value(nil)
	return err == nil
}

func IsValidIntString(val reflect.Value, kind reflect.Kind) bool {
	if kind != reflect.String {
		return false
	}
	_, e := strconv.ParseInt(fmt.Sprintf("%v", val.Interface()), 10, 64)

	return e == nil
}

func IsValidFloatString(val reflect.Value, kind reflect.Kind) bool {
	if kind != reflect.String {
		return false
	}
	_, e := strconv.ParseFloat(fmt.Sprintf("%v", val.Interface()), 64)
	return e == nil
}

// maxSafeFloatInt is 2^53-1, the largest integer n for which float64(n) cannot
// be the rounded result of a different integer (JavaScript's
// Number.MAX_SAFE_INTEGER). float64(2^53) is ambiguous: 2^53+1 rounds to it.
const maxSafeFloatInt = 1<<53 - 1

// isWholeNumber reports whether f is finite and has no fractional part.
func isWholeNumber(f float64) bool {
	return !math.IsInf(f, 0) && f == math.Trunc(f)
}

// coerceFloatID coerces a float ID variable to an int64.
//
// Decoding JSON into an `any` without json.Decoder.UseNumber turns an integer
// ID such as {"id": 4} into float64(4). The spec accepts an integer for ID, so
// it is accepted here, but returned as int64: consumers format a float64 ID
// with a fractional part (gqlgen's UnmarshalID yields "4.000000").
//
// Requires: val is a Float32 or Float64 value.
// Ensures:  returns int64(val) when val is a whole number no larger in
// magnitude than maxSafeFloatInt; otherwise returns an error at path.
func coerceFloatID(path ast.Path, val reflect.Value) (any, *gqlerror.Error) {
	f := val.Float()
	if !isWholeNumber(f) {
		return nil, gqlerror.ErrorPathf(path, "cannot use %s as ID", val.Kind())
	}
	if math.Abs(f) > maxSafeFloatInt {
		return nil, gqlerror.ErrorPathf(
			path,
			"cannot use %g as ID: integers beyond 2^53-1 may have been rounded; "+
				"decode variables with json.Decoder.UseNumber",
			f,
		)
	}
	return int64(f), nil
}
