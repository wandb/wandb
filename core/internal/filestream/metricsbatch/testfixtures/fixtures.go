package testfixtures

import (
	"math"

	"google.golang.org/protobuf/types/known/structpb"

	filestreamv1 "github.com/wandb/wandb/core/internal/filestream/proto"
	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// A Fixture declares one test value with its expected wire kind and
// extended JSON text, independent of the implementation.
//
// For KIND_JSON, json holds the value that the builder emits. The test
// decodes both sides before comparing, so object key order does not
// matter. A nested float with no fractional part is emitted as an
// integer: 1.0 is 1.
type Fixture struct {
	name string
	Item *spb.HistoryItem
	Kind filestreamv1.MetricsBatch_Kind
	JSON string

	// Absent is true when RunHistory stores nothing for the value,
	// so the row has no cell.
	Absent bool
}

func (f Fixture) Name() string { return f.name }

const (
	kNull   = filestreamv1.MetricsBatch_KIND_NULL
	kBool   = filestreamv1.MetricsBatch_KIND_BOOL
	kInt    = filestreamv1.MetricsBatch_KIND_INT
	kFloat  = filestreamv1.MetricsBatch_KIND_FLOAT
	kString = filestreamv1.MetricsBatch_KIND_STRING
	kJSON   = filestreamv1.MetricsBatch_KIND_JSON
)

func fx(
	name string,
	item *spb.HistoryItem,
	kind filestreamv1.MetricsBatch_Kind,
	json string,
) Fixture {
	return Fixture{name: name, Item: item, Kind: kind, JSON: json}
}

func JSON(key, s string) *spb.HistoryItem {
	return &spb.HistoryItem{Key: key, Value: &spb.HistoryItem_Json{Json: s}}
}

func None(key string) *spb.HistoryItem {
	return &spb.HistoryItem{
		Key:   key,
		Value: &spb.HistoryItem_None{None: structpb.NullValue_NULL_VALUE},
	}
}

func Boolean(key string, b bool) *spb.HistoryItem {
	return &spb.HistoryItem{Key: key, Value: &spb.HistoryItem_Boolean{Boolean: b}}
}

func Integer(key string, i int64) *spb.HistoryItem {
	return &spb.HistoryItem{Key: key, Value: &spb.HistoryItem_Integer{Integer: i}}
}

func Number(key string, f float64) *spb.HistoryItem {
	return &spb.HistoryItem{Key: key, Value: &spb.HistoryItem_Number{Number: f}}
}

func Text(key, s string) *spb.HistoryItem {
	return &spb.HistoryItem{Key: key, Value: &spb.HistoryItem_Text{Text: s}}
}

var Fixtures = []Fixture{
	fx("json/negative integer zero", JSON("json", `-0`), kInt, `0`),
	fx("json/nested",
		JSON("json", `{"b":1.0,"a":[1.0,-0.0,NaN,{"z":9007199254740993,"y":"x\ud800"}],"c":{}}`),
		kJSON, `{"a":[1,-0,NaN,{"y":"x�","z":9007199254740993}],"b":1}`),
	fx("json/float", JSON("json", `1.0`), kFloat, `1.0`),
	fx("json/exact integer", JSON("json", `9007199254740993`), kInt, `9007199254740993`),
	fx("json/wide integer", JSON("json", `99999999999999999999`), kFloat, `1e+20`),
	fx("json/min int64", JSON("json", `-9223372036854775808`), kInt, `-9223372036854775808`),
	fx("json/null", JSON("json", `null`), kNull, `null`),
	fx("json/true", JSON("json", `true`), kBool, `true`),
	fx("json/string", JSON("json", `"s"`), kString, `"s"`),
	fx("json/surrogate", JSON("json", `"\ud800"`), kString, `"�"`),
	fx("json/NaN", JSON("json", `NaN`), kFloat, `NaN`),
	fx("json/whitespace scalar", JSON("json", ` 1 `), kInt, `1`),
	fx("json/fraction", JSON("json", `1.50`), kFloat, `1.5`),
	fx("json/exponent", JSON("json", `1e2`), kFloat, `100.0`),
	fx("json/Infinity", JSON("json", `Infinity`), kFloat, `Infinity`),
	fx("json/-Infinity", JSON("json", `-Infinity`), kFloat, `-Infinity`),
	fx(
		"json/overflow boundary",
		JSON("json", `9223372036854775808`),
		kFloat,
		`9.223372036854776e+18`,
	),
	fx(
		"json/negative overflow",
		JSON("json", `-9223372036854775809`),
		kFloat,
		`-9.223372036854776e+18`,
	),

	fx("none/null", None("none"), kNull, `null`),

	fx("boolean/false", Boolean("bool", false), kBool, `false`),
	fx("boolean/true", Boolean("bool", true), kBool, `true`),

	fx("integer/zero", Integer("int", 0), kInt, `0`),
	fx("integer/negative", Integer("int", -12345), kInt, `-12345`),
	fx("integer/max int64", Integer("int", math.MaxInt64), kInt, `9223372036854775807`),
	fx("integer/min int64", Integer("int", math.MinInt64), kInt, `-9223372036854775808`),
	fx("integer/above 2^53", Integer("int", 1<<53+1), kInt, `9007199254740993`),

	fx("number/integral value", Number("number", 1.0), kFloat, `1.0`),
	fx("number/positive zero", Number("number", 0.0), kFloat, `0.0`),
	fx("number/negative zero", Number("number", math.Copysign(0, -1)), kFloat, `-0.0`),
	fx("number/fraction", Number("number", 1.0/3.0), kFloat, `0.3333333333333333`),
	fx(
		"number/smallest subnormal",
		Number("number", math.SmallestNonzeroFloat64),
		kFloat,
		`5e-324`,
	),
	fx(
		"number/largest finite",
		Number("number", math.MaxFloat64),
		kFloat,
		`1.7976931348623157e+308`,
	),
	fx("number/NaN", Number("number", math.NaN()), kFloat, `NaN`),
	fx("number/+Infinity", Number("number", math.Inf(1)), kFloat, `Infinity`),
	fx("number/-Infinity", Number("number", math.Inf(-1)), kFloat, `-Infinity`),

	fx("text/numeric", Text("text", "007"), kString, `"007"`),
	fx("text/empty", Text("text", ""), kString, `""`),
	fx("text/unicode", Text("text", "héllo 🌍"), kString, `"héllo 🌍"`),
	fx("text/escapes", Text("text", "a\"b\\c\n\t\x01"), kString, `"a\"b\\c\n\t\u0001"`),

	fx("json/object", JSON("json", `{"a": 1, "b": "x"}`), kJSON, `{"a":1,"b":"x"}`),
	fx("json/array", JSON("json", `[1, 2.5, "three", null]`), kJSON, `[1,2.5,"three",null]`),
	{name: "json/empty object", Item: JSON("json", `{}`), Absent: true},
	fx("json/empty array", JSON("json", `[]`), kJSON, `[]`),
	fx("json/scalar text", JSON("json", `"scalar"`), kString, `"scalar"`),
	fx("json/whitespace", JSON("json", "  {  \"a\" :\n\t [ 1 , 2 ] }  "), kJSON, `{"a":[1,2]}`),
	fx("json/nested non-finite", JSON("json", `{"nan": NaN, "pos": Infinity, "neg": -Infinity}`),
		kJSON, `{"nan":NaN,"neg":-Infinity,"pos":Infinity}`),
	fx("json/int wider than int64", JSON("json", `{"big": 123456789012345678901234567890}`),
		kJSON, `{"big":1.2345678901234568e+29}`),
}
