package leetmcp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/wandb/wandb/core/internal/leet"
)

// tool is one MCP tool: a wandb leet verb.
type tool struct {
	name        string
	description string

	// options is the zero value of the verb's options struct, whose fields
	// are the tool's inputs besides path and run.
	options any

	// perRun is whether the tool reads one run and takes the run input.
	perRun bool

	// required names the inputs a call must give.
	required []string

	// readOnly is whether the tool changes nothing, for the readOnlyHint
	// annotation.
	readOnly bool

	// ui is the URI of the MCP App that renders the tool's result, named
	// in _meta.ui for a client that renders apps.
	ui string

	// run writes the tool's JSON object to w, or returns the error to
	// report as a leet.error/1 object.
	run func(s *server, args json.RawMessage, w io.Writer) error
}

var tools = []tool{
	{
		name: "leet_runs",
		description: "List the runs of a wandb directory or a W&B project as JSON: how" +
			" many are in each state, then the runs newest first with each run's ID, name," +
			" project, state, exit code, last step, tags and notes, whether LEET has it" +
			" selected or pinned and, with summary_keys, its latest summary values. A run" +
			" directory or .wandb file lists that one run.",
		options:  leet.RunsQuery{},
		readOnly: true,
		run: func(s *server, args json.RawMessage, w io.Writer) error {
			var q leet.RunsQuery
			src, err := decodeArguments(args, &q, false)
			if err != nil {
				return err
			}
			return s.listRuns(src, q, w)
		},
	},
	{
		name: "leet_history",
		description: "The metric series of a run as JSON, from a local file or a W&B run" +
			" URL: the logged rows of the selected keys, or with bins their min, max," +
			" average and last value per bin, equal-width locally and server-chosen for" +
			" a URL. When more rows exist than one call returns, pass next_cursor back" +
			" as after.",
		options:  leet.HistoryQuery{},
		perRun:   true,
		required: []string{"keys"},
		readOnly: true,
		run:      perRun(leet.QueryHistory, leet.QueryRemoteHistory),
	},
	{
		name: "leet_summary",
		description: "A run's state, exit code, last step, latest metrics, config, the keys" +
			" it logged with their count, last value and last step, and its last 50" +
			" console lines as JSON, from a local file or a W&B run URL. For a URL," +
			" exit_code and history_keys are null.",
		options:  leet.SummaryQuery{},
		perRun:   true,
		readOnly: true,
		run:      perRun(leet.QuerySummary, leet.QueryRemoteSummary),
	},
	{
		name: "leet_console",
		description: "The console output of a run as JSON with ANSI escapes stripped, from a" +
			" local file or a W&B run URL: grep and since select lines, last keeps the" +
			" last N of them, and limit with after pages through them from the start.",
		options:  leet.ConsoleQuery{},
		perRun:   true,
		readOnly: true,
		run:      perRun(leet.QueryConsole, leet.QueryRemoteConsole),
	},
	{
		name: "leet_system",
		description: "The system metrics of a run (CPU, memory, GPU, disk, network) as" +
			" JSON, from a local file or a W&B run URL: samples over time, or with bins" +
			" their min, max, average and last value per bin with each metric's title and" +
			" unit. Keys carry the system. prefix. A W&B URL needs bins, whose edges the" +
			" server chooses.",
		options:  leet.SystemQuery{},
		perRun:   true,
		readOnly: true,
		run:      perRun(leet.QuerySystem, leet.QueryRemoteSystem),
	},
	{
		name: "leet_view",
		description: "Show the user LEET charts: opens the LEET panel with the runs of a" +
			" wandb directory or a W&B project and one chart per key for the selected runs," +
			" else the newest three, which the user can toggle; the panel refreshes running" +
			" runs every 15 s. Returns the view shown and how many runs it lists by state.",
		options:  viewOptions{},
		readOnly: true,
		ui:       panelURI,
		run:      runView,
	},
	{
		name: "leet_session",
		description: "Steer the LEET a user has open on a wandb directory: select, pin or" +
			" open runs, set a filter, focus a chart, put the crosshair on a step, press a" +
			" key binding by name, or report what it shows with status. Fails with" +
			" no_session when no LEET shows the directory. Local directories only.",
		options:  sessionOptions{},
		required: []string{"method"},
		run:      runSession,
	},
}

// followInputs are the options of the follow mode of a verb, which a tool
// never uses: a result is one object.
var followInputs = []string{"follow", "idle_timeout"}

// pathDoc documents the path input of every tool.
const pathDoc = "A project directory, its wandb directory, a run directory, a .wandb" +
	" file, or a W&B URL (https://<host>/<entity>/<project>, or /runs/<id> for one run)." +
	" Defaults to the wandb directory of $WANDB_DIR or of the server's working directory," +
	" else the only one found below it."

// controlMethod is a method of the control channel, for the method enum of
// the leet_session schema.
type controlMethod string

// sessionOptions are the inputs of leet_session besides path.
type sessionOptions struct {
	Method controlMethod   `json:"method" doc:"What LEET should do or report."`
	Params json.RawMessage `json:"params" doc:"The parameters of the method as an object, e.g. {\"filter\": \"cfg.lr>=0.001\"} for runs.select."`
}

// viewOptions are the inputs of leet_view besides path.
type viewOptions struct {
	Filter string   `json:"filter" doc:"List only the runs matching this filter, in the language of the LEET runs sidebar, e.g. 'name:resnet cfg.lr>=0.001'."`
	Glob   bool     `json:"glob"   doc:"Match the patterns of the filter as globs instead of regexes."`
	Keys   []string `json:"keys"   doc:"Metric keys or globs with * and ? to chart, e.g. train/loss or train/*. Empty or a glob charts the first three matching keys of the first charted run."`
}

// source is the run a tool call reads: the path of its wandb directory, run
// directory or .wandb file and the run selected within a directory, or the
// W&B URL of a project or run.
type source struct{ path, run, url string }

// decodeArguments splits the arguments of a tool call into the source and
// the options struct options points to, rejecting inputs the tool does not
// take.
func decodeArguments(args json.RawMessage, options any, perRun bool) (source, error) {
	var src source
	fields := make(map[string]json.RawMessage)
	if len(args) > 0 && json.Unmarshal(args, &fields) != nil {
		return src, badRequest("arguments must be an object")
	}
	if err := src.take(fields, perRun); err != nil {
		return src, err
	}
	if err := decodeOptions(fields, options); err != nil {
		return src, err
	}

	switch {
	case src.path == "":
		err := src.findDefault()
		return src, err
	case strings.HasPrefix(src.path, "http://"), strings.HasPrefix(src.path, "https://"):
		if src.run != "" {
			return src, badRequest("run cannot be used with a URL")
		}
		src.url, src.path = src.path, ""
		return src, nil
	}
	if path, err := filepath.EvalSymlinks(src.path); err == nil {
		src.path = path
	}
	src.path = leet.WandbDir(src.path)
	return src, nil
}

// take moves the path input and, with perRun, the run input from fields
// into the source, and rejects the inputs that follow a run.
func (src *source) take(fields map[string]json.RawMessage, perRun bool) error {
	inputs := map[string]*string{"path": &src.path}
	if perRun {
		inputs["run"] = &src.run
	}
	for name, dst := range inputs {
		if raw, ok := fields[name]; ok {
			if json.Unmarshal(raw, dst) != nil {
				return badRequest("%s has the wrong type", name)
			}
			delete(fields, name)
		}
	}
	// JSON decoding matches field names in any case, so the check does too.
	for key := range fields {
		for _, name := range followInputs {
			if strings.EqualFold(key, name) {
				return badRequest("%s is not available to a tool: call again for new rows", name)
			}
		}
	}
	return nil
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

// remoteSource parses a W&B URL, which must name the configured server:
// a URL under one of its app prefixes, on http or https, is the same page
// on the server.
func (s *server) remoteSource(rawURL string) (*leet.RemoteRunParams, error) {
	noCredentials := &leet.QueryError{
		Code:    "not_available",
		Message: "no W&B credentials: run wandb login and restart the server",
	}
	if s.baseURL == "" {
		return nil, noCredentials
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(rawURL, "https://"), "http://")
	for _, app := range s.appURLs {
		app = strings.TrimPrefix(app, "https://")
		if len(rest) > len(app) && rest[len(app)] == '/' &&
			strings.EqualFold(rest[:len(app)], app) {
			rawURL = s.baseURL + rest[len(app):]
			break
		}
	}
	params, err := leet.ParseRemoteURL(rawURL)
	if err != nil {
		return nil, badRequest("%v", err)
	}
	if !strings.EqualFold(params.BaseURL, s.baseURL) {
		return nil, badRequest("URL host %s is not the configured W&B server %s",
			strings.TrimPrefix(strings.TrimPrefix(params.BaseURL, "https://"), "http://"),
			s.baseURL)
	}
	if os.Getenv("WANDB_API_KEY") == "" {
		return nil, noCredentials
	}
	return params, nil
}

// searchDepth is how many levels below the working directory a call
// without a path looks for wandb directories, and searchEntries how many
// files and directories it looks at before it gives up.
const (
	searchDepth   = 3
	searchEntries = 20000
)

// findDefault sets the path of a call that gave none: $WANDB_DIR or the
// working directory when it holds runs, else its wandb directory with
// runs, as wandb.init writes it, else the only one up to searchDepth
// levels below. The file system root and the home directory are not
// searched.
func (src *source) findDefault() error {
	root, err := filepath.Abs(cmp.Or(os.Getenv("WANDB_DIR"), "."))
	if err != nil {
		return err
	}
	// The search does not enter a root that is a symlink.
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if src.path = leet.WandbDir(root); src.path != root || leet.HasRuns(root) {
		return nil
	}
	var found []string
	all := true
	if home, _ := os.UserHomeDir(); root != home && root != filepath.Dir(root) {
		found, all = findWandbDirs(root)
	}
	switch {
	case len(found) == 1 && all:
		src.path = found[0]
		return nil
	case len(found) == 0:
		reason := "no wandb directory with runs in"
		if !all {
			reason = "too many files to search for a wandb directory in"
		}
		return &leet.QueryError{Code: "path_not_found", Message: fmt.Sprintf(
			"%s %s: pass path, a project directory or its wandb directory", reason, root)}
	}
	return badRequest("pass path, one of the wandb directories under %s: %s",
		root, strings.Join(found[:min(len(found), 10)], ", "))
}

// findWandbDirs returns the wandb directories with runs up to searchDepth
// levels below root, without entering hidden directories, and whether it
// looked at all of them before running out of searchEntries.
func findWandbDirs(root string) (found []string, all bool) {
	entries := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		entries++
		if entries > searchEntries {
			return errors.New("too many entries")
		}
		if err != nil || !d.IsDir() || path == root {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		switch name := d.Name(); {
		case name == "wandb" || name == ".wandb":
			if leet.WandbDir(filepath.Dir(path)) == path {
				found = append(found, path)
			}
			return filepath.SkipDir
		case strings.HasPrefix(name, "."), name == "node_modules",
			strings.Count(rel, string(filepath.Separator)) >= searchDepth-1:
			return filepath.SkipDir
		}
		return nil
	})
	return found, err == nil
}

func badRequest(format string, args ...any) error {
	return &leet.QueryError{Code: "bad_request", Message: fmt.Sprintf(format, args...)}
}

// listRuns writes the leet.runs/1 object of a wandb directory or a W&B
// project.
func (s *server) listRuns(src source, q leet.RunsQuery, w io.Writer) error {
	if src.url == "" {
		return leet.ListRuns(src.path, "", q, w)
	}
	params, err := s.remoteSource(src.url)
	if err != nil {
		return err
	}
	return leet.ListRemoteRuns(params, q, w)
}

// perRun adapts the local and remote queries of one run to a tool's run
// function.
func perRun[Q any](
	local func(wandbDir, runFile, run string, q Q, w io.Writer) error,
	remote func(params *leet.RemoteRunParams, q Q, w io.Writer) error,
) func(*server, json.RawMessage, io.Writer) error {
	return func(s *server, args json.RawMessage, w io.Writer) error {
		var q Q
		src, err := decodeArguments(args, &q, true)
		if err != nil {
			return err
		}
		if src.url != "" {
			params, err := s.remoteSource(src.url)
			if err != nil {
				return err
			}
			return remote(params, q, w)
		}
		return local(src.path, "", src.run, q, w)
	}
}

// runSession sends a request to the LEET showing the wandb directory of
// the path and writes its result. An error reply is a bad_request, or
// not_available while LEET waits for user input.
func runSession(_ *server, args json.RawMessage, w io.Writer) error {
	var o sessionOptions
	src, err := decodeArguments(args, &o, false)
	if err != nil {
		return err
	}
	if src.url != "" {
		return badRequest("a LEET session shows a local wandb directory")
	}
	if _, err := os.Stat(src.path); err != nil {
		return err
	}
	file, err := leet.QueryRunFile(src.path, "")
	if err != nil {
		return err
	}
	if file != "" {
		src.path = filepath.Dir(filepath.Dir(file))
	}
	if len(o.Params) == 0 {
		o.Params = json.RawMessage("{}")
	}
	request, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": o.Method, "params": o.Params,
	})
	var reply bytes.Buffer
	err = leet.SessionRequest(src.path, string(request), &reply)
	if err != nil && !errors.Is(err, leet.ErrSessionReplyError) {
		return err
	}
	var parsed struct {
		Result json.RawMessage    `json:"result"`
		Error  *leet.ControlError `json:"error"`
	}
	if err := json.Unmarshal(reply.Bytes(), &parsed); err != nil {
		return err
	}
	if parsed.Error != nil {
		code := "bad_request"
		switch parsed.Error.Code {
		case -32000:
			code = "internal"
		case -32001:
			code = "not_available"
		}
		return &leet.QueryError{Code: code, Message: parsed.Error.Message}
	}
	_, err = w.Write(parsed.Result)
	return err
}

// runView writes the leet.view/1 object: the view the LEET panel shows and
// the runs of the path as leet_runs lists them.
func runView(s *server, args json.RawMessage, w io.Writer) error {
	var o viewOptions
	src, err := decodeArguments(args, &o, false)
	if err != nil {
		return err
	}
	var runs bytes.Buffer
	err = s.listRuns(src, leet.RunsQuery{Filter: o.Filter, Glob: o.Glob}, &runs)
	if err != nil {
		return err
	}
	return writeJSON(w, map[string]any{
		"schema": "leet.view/1",
		"view": map[string]any{
			"filter": o.Filter,
			"glob":   o.Glob,
			"keys":   append([]string{}, o.Keys...),
			"x_axis": "_step",
		},
		"runs": json.RawMessage(runs.Bytes()),
	})
}

// listTools returns the result of tools/list. A tool whose result an app
// renders is listed for a client that renders apps only, with the app in
// its _meta.ui.
func listTools(apps bool) map[string]any {
	list := make([]any, 0, len(tools))
	for _, t := range tools {
		if t.ui != "" && !apps {
			continue
		}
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
		if t.ui != "" {
			entry["_meta"] = map[string]any{"ui": map[string]any{"resourceUri": t.ui}}
		}
		list = append(list, entry)
	}
	return map[string]any{"tools": list}
}

// inputSchema is the JSON schema of a tool's arguments: path, run for a
// tool of one run, and the fields of its options under their json names.
func inputSchema(t tool) map[string]any {
	props := map[string]any{"path": map[string]any{"type": "string", "description": pathDoc}}
	if t.perRun {
		props["run"] = map[string]any{"type": "string", "description": leet.RunDoc}
	}
	options := reflect.TypeOf(t.options)
	for i := range options.NumField() {
		f := options.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !slices.Contains(followInputs, name) {
			props[name] = property(f)
		}
	}
	schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if t.required != nil {
		schema["required"] = t.required
	}
	return schema
}

// property is the JSON schema of one field of an options struct.
func property(f reflect.StructField) map[string]any {
	p := map[string]any{"description": f.Tag.Get("doc")}
	switch f.Type {
	case reflect.TypeFor[string]():
		p["type"] = "string"
	case reflect.TypeFor[int](), reflect.TypeFor[int64](), reflect.TypeFor[*int64]():
		p["type"] = "integer"
	case reflect.TypeFor[bool]():
		p["type"] = "boolean"
	case reflect.TypeFor[[]string]():
		p["type"], p["items"] = "array", map[string]any{"type": "string"}
	case reflect.TypeFor[json.RawMessage]():
		p["type"] = "object"
	case reflect.TypeFor[controlMethod]():
		p["type"], p["enum"] = "string", leet.ControlMethods
	default:
		panic(fmt.Sprintf("leetmcp: no JSON schema for %s %s", f.Name, f.Type))
	}
	return p
}
