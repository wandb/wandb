package leetmcp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/wandb/wandb/core/internal/leet"
)

// tool is one MCP tool: a wandb leet verb.
type tool struct {
	name        string
	description string

	// options is the zero value of the verb's options struct, whose fields
	// are the tool's inputs besides path.
	options any

	// readOnly is whether the tool changes nothing, for the readOnlyHint
	// annotation.
	readOnly bool

	// run writes the tool's JSON object to w, or returns the error to
	// report as a leet.error/1 object.
	run func(args json.RawMessage, w io.Writer) error
}

var tools = []tool{
	{
		name: "leet_runs",
		description: "List the runs of a local wandb directory as JSON: how many are in" +
			" each state, then the runs newest first with each run's ID, name, project," +
			" state, exit code, last step, tags and notes," +
			" whether LEET has it selected or pinned and, with summary_keys, its latest" +
			" summary values. A run directory or .wandb file lists that one run.",
		options:  leet.RunsQuery{},
		readOnly: true,
		run: func(args json.RawMessage, w io.Writer) error {
			var q leet.RunsQuery
			path, err := decodeArguments(args, &q)
			if err != nil {
				return err
			}
			return leet.ListRuns(path, "", q, w)
		},
	},
}

// pathDoc documents the path input of every tool.
const pathDoc = "A wandb directory, run directory or .wandb file. Defaults to the wandb" +
	" directory under $WANDB_DIR or the working directory."

// decodeArguments decodes the arguments of a tool call into the options
// struct options points to and returns the path input, rejecting inputs
// the tool does not take.
func decodeArguments(args json.RawMessage, options any) (string, error) {
	fields := make(map[string]json.RawMessage)
	if len(args) > 0 && json.Unmarshal(args, &fields) != nil {
		return "", badRequest("arguments must be an object")
	}
	var path string
	if raw, ok := fields["path"]; ok {
		if json.Unmarshal(raw, &path) != nil {
			return "", badRequest("path has the wrong type")
		}
		delete(fields, "path")
	}
	if err := decodeOptions(fields, options); err != nil {
		return "", err
	}

	if path == "" {
		path = defaultPath()
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return path, nil
}

// decodeOptions decodes the inputs in fields into the options struct
// options points to, rejecting the ones it does not have.
func decodeOptions(fields map[string]json.RawMessage, options any) error {
	rest, _ := json.Marshal(fields)
	dec := json.NewDecoder(bytes.NewReader(rest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(options); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return badRequest("%s has the wrong type", typeErr.Field)
		}
		return badRequest("%s", strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

// defaultPath is the wandb directory of the working directory, or of
// $WANDB_DIR, as wandb.init writes it.
func defaultPath() string {
	root := cmp.Or(os.Getenv("WANDB_DIR"), ".")
	if info, err := os.Stat(filepath.Join(root, ".wandb")); err == nil && info.IsDir() {
		return filepath.Join(root, ".wandb")
	}
	return filepath.Join(root, "wandb")
}

func badRequest(format string, args ...any) error {
	return &leet.QueryError{Code: "bad_request", Message: fmt.Sprintf(format, args...)}
}

// listTools returns the result of tools/list.
func listTools() map[string]any {
	list := make([]any, 0, len(tools))
	for _, t := range tools {
		entry := map[string]any{
			"name":        t.name,
			"description": t.description,
			"inputSchema": inputSchema(t),
			"annotations": map[string]any{
				"readOnlyHint":    t.readOnly,
				"destructiveHint": false,
				"openWorldHint":   false,
			},
		}
		list = append(list, entry)
	}
	return map[string]any{"tools": list}
}

// inputSchema is the JSON schema of a tool's arguments: path and the
// fields of its options under their json names.
func inputSchema(t tool) map[string]any {
	props := map[string]any{"path": map[string]any{"type": "string", "description": pathDoc}}
	options := reflect.TypeOf(t.options)
	for i := range options.NumField() {
		f := options.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		props[name] = property(f)
	}
	return map[string]any{"type": "object", "properties": props, "additionalProperties": false}
}

// property is the JSON schema of one field of an options struct.
func property(f reflect.StructField) map[string]any {
	p := map[string]any{"description": f.Tag.Get("doc")}
	switch f.Type {
	case reflect.TypeFor[string]():
		p["type"] = "string"
	case reflect.TypeFor[int]():
		p["type"] = "integer"
	case reflect.TypeFor[bool]():
		p["type"] = "boolean"
	case reflect.TypeFor[[]string]():
		p["type"], p["items"] = "array", map[string]any{"type": "string"}
	default:
		panic(fmt.Sprintf("leetmcp: no JSON schema for %s %s", f.Name, f.Type))
	}
	return p
}
