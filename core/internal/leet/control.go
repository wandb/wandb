package leet

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/wandb/wandb/core/internal/observability"
)

// ControlMsg is a request from wandb leet session to the running LEET,
// delivered to the Model through the channel in ModelParams.Control.
type ControlMsg struct {
	Method string
	Params json.RawMessage

	// Reply receives the reply. It is buffered.
	Reply chan<- ControlReply
}

// ControlReply is the result of a ControlMsg, or its error.
type ControlReply struct {
	Result any
	Err    *ControlError
}

// ControlError is a JSON-RPC 2.0 error.
type ControlError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// The JSON-RPC error codes of the control channel.
const (
	controlErrNoReply        = -32000
	controlErrBusy           = -32001
	controlErrInvalidRequest = -32600
	controlErrMethodNotFound = -32601
	controlErrParse          = -32700
)

// controlLockName is the file in a wandb directory that says how to reach
// the LEET showing it.
const controlLockName = ".wandb-leet.lock"

// controlLock is the content of the lock file.
type controlLock struct {
	PID int `json:"pid"`

	// Address is "unix:<socket path>" or "tcp:127.0.0.1:<port>".
	Address string `json:"address"`

	// Token is the secret a TCP client sends first, or null on a socket.
	Token   *string `json:"token"`
	Started string  `json:"started"`
}

// ServeControl answers wandb leet session requests for the LEET showing
// wandbDir until ctx is done, then removes its socket and lock file.
//
// Each request goes to the Model receiving on control. The lock file is
// not written when wandbDir is not writable; LEET still serves its socket.
func ServeControl(
	ctx context.Context,
	wandbDir string,
	control chan<- ControlMsg,
	logger *observability.CoreLogger,
) {
	listener, address, token, err := listenControl()
	if err != nil {
		logger.Error(fmt.Sprintf("control: not listening: %v", err))
		return
	}

	lockPath := filepath.Join(wandbDir, controlLockName)
	lock := controlLock{
		PID:     os.Getpid(),
		Address: address,
		Started: time.Now().UTC().Format(time.RFC3339),
	}
	if token != "" {
		lock.Token = &token
	}
	writeControlLock(lockPath, lock, logger)

	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		go serveControlConn(conn, token, control)
	}

	if sock, ok := strings.CutPrefix(address, "unix:"); ok {
		_ = os.Remove(sock)
	}
	if cur, err := readControlLock(lockPath); err == nil && cur.PID == os.Getpid() {
		_ = os.Remove(lockPath)
	}
}

// listenControl listens on a Unix socket in a private directory next to
// the LEET config file, or on localhost with a token when it cannot.
func listenControl() (listener net.Listener, address, token string, err error) {
	dir := controlSocketDir()
	_ = os.MkdirAll(dir, 0o700)
	_ = os.Chmod(dir, 0o700)
	sock := filepath.Join(dir, controlSocketName(os.Getpid()))
	_ = os.Remove(sock)
	if listener, err = net.Listen("unix", sock); err == nil {
		_ = os.Chmod(sock, 0o600)
		return listener, "unix:" + sock, "", nil
	}

	if listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
		return nil, "", "", err
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		listener.Close()
		return nil, "", "", err
	}
	return listener, "tcp:" + listener.Addr().String(), hex.EncodeToString(secret), nil
}

// controlSocketDir is the private directory next to the LEET config file
// that holds the control sockets.
func controlSocketDir() string {
	return filepath.Join(filepath.Dir(leetConfigPath()), controlSocketDirName)
}

const controlSocketDirName = "leet-sockets"

// controlSocketName is the file name of the control socket of the LEET
// with the given PID.
func controlSocketName(pid int) string {
	return fmt.Sprintf("leet-%d.sock", pid)
}

// writeControlLock claims path for this LEET, taking it from a LEET that
// held it: the newest LEET on a directory is the one a session reaches.
func writeControlLock(path string, lock controlLock, logger *observability.CoreLogger) {
	data, _ := json.Marshal(lock)
	f, err := os.CreateTemp(filepath.Dir(path), controlLockName+".*")
	if err == nil {
		_, err = f.Write(data)
		err = errors.Join(err, f.Close())
		if err == nil {
			err = os.Rename(f.Name(), path)
		}
		if err != nil {
			_ = os.Remove(f.Name())
		}
	}
	if err != nil {
		logger.Debug(fmt.Sprintf("control: not writing %s: %v", path, err))
	}
}

// serveControlConn answers the requests of one connection, one at a time.
// A connection that sends nothing for 15 seconds is closed.
func serveControlConn(conn net.Conn, token string, control chan<- ControlMsg) {
	defer conn.Close()
	sc := bufio.NewScanner(conn)
	sc.Buffer(nil, 1<<20)
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))

	if token != "" {
		var hello struct {
			Token string `json:"token"`
		}
		if !sc.Scan() || json.Unmarshal(sc.Bytes(), &hello) != nil ||
			subtle.ConstantTimeCompare([]byte(hello.Token), []byte(token)) != 1 {
			return
		}
	}

	enc := json.NewEncoder(conn)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		if !sc.Scan() {
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		var reply ControlReply
		var typeErr *json.UnmarshalTypeError
		switch err := json.Unmarshal(sc.Bytes(), &req); {
		case errors.As(err, &typeErr):
			reply = controlError(controlErrInvalidRequest,
				"invalid request: expected a JSON-RPC object")
		case err != nil:
			reply = controlError(controlErrParse, "parse error: %v", err)
		case req.Method == "":
			reply = controlError(controlErrInvalidRequest, "invalid request: method is required")
		default:
			reply = requestControl(control, req.Method, req.Params)
		}

		resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if reply.Err != nil {
			resp["error"] = reply.Err
		} else {
			resp["result"] = reply.Result
		}
		if enc.Encode(resp) != nil {
			return
		}
	}
}

// requestControl sends a request to the Model and waits at most 10 seconds
// for its reply.
func requestControl(
	control chan<- ControlMsg,
	method string,
	params json.RawMessage,
) ControlReply {
	reply := make(chan ControlReply, 1)
	timeout := time.After(10 * time.Second)
	select {
	case control <- ControlMsg{Method: method, Params: params, Reply: reply}:
	case <-timeout:
		return controlError(controlErrNoReply, "no reply")
	}
	select {
	case r := <-reply:
		return r
	case <-timeout:
		return controlError(controlErrNoReply, "no reply")
	}
}

func controlError(code int, format string, args ...any) ControlReply {
	return ControlReply{Err: &ControlError{Code: code, Message: fmt.Sprintf(format, args...)}}
}

// waitForControl returns a command that delivers the next control request
// unless LEET restarts first, or nil when LEET has no control channel.
func (m *Model) waitForControl() tea.Cmd {
	if m.control == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case msg := <-m.control:
			return msg
		case <-m.restarting:
			return nil
		}
	}
}

// controlHandlers answer the control methods on the current view.
var controlHandlers = map[string]func(*Model, json.RawMessage) (ControlReply, tea.Cmd){
	"status": func(m *Model, _ json.RawMessage) (ControlReply, tea.Cmd) {
		return ControlReply{Result: m.controlStatus()}, nil
	},
}

// ControlMethods are the methods of the control channel.
var ControlMethods = slices.Sorted(maps.Keys(controlHandlers))

// handleControl answers a control request on the current view and returns
// the commands its changes need.
func (m *Model) handleControl(msg ControlMsg) (ControlReply, tea.Cmd) {
	if kind := m.pendingInput(); kind != "" && msg.Method != "status" {
		return controlError(controlErrBusy, "busy: LEET is waiting for user input (%s)", kind), nil
	}
	handle, ok := controlHandlers[msg.Method]
	if !ok {
		return controlError(controlErrMethodNotFound, "unknown method %q", msg.Method), nil
	}
	return handle(m, msg.Params)
}

// pendingInput names the input the user is in the middle of, or "".
func (m *Model) pendingInput() string {
	switch {
	case m.help.IsActive():
		return "help"
	case m.config.IsAwaitingGridConfig():
		return "grid_config"
	case m.mode == viewModeWorkspace && m.workspace.pendingSelectAll != nil:
		return "select_all"
	case m.isAwaitingUserInput():
		return "filter"
	}
	return ""
}

// controlRun returns the run of the run and inspect views, or nil in the
// workspace.
func (m *Model) controlRun() *Run {
	if m.mode == viewModeWorkspace {
		return nil
	}
	return m.run
}

func (m *Model) controlStatus() map[string]any {
	w := m.workspace
	mode := "workspace"
	metrics, system, focus := w.metricsGrid, w.systemMetricsFilter, w.focus
	var open any
	if r := m.controlRun(); r != nil {
		open = filepath.Base(filepath.Dir(r.RunFile()))
		mode = "run"
		if m.mode == viewModeInspect {
			mode = "inspect"
		}
		metrics, system, focus = r.metricsGrid, r.rightSidebar.metricsGrid.filter, r.focus
	}
	var focused any
	if focus.Type == FocusMainChart {
		focused = focus.Title
	}
	return map[string]any{
		"mode":                  mode,
		"wandb_dir":             localWandbDir(w.backend),
		"open_run":              open,
		"cursor_run":            orNil(w.SelectedRunKey()),
		"selected_runs":         append([]string{}, slices.Sorted(maps.Keys(w.selectedRuns))...),
		"pinned_run":            orNil(w.pinnedRun),
		"runs_filter":           controlFilterJSON(w.filter.Query(), w.filter.Mode()),
		"metrics_filter":        controlFilterJSON(metrics.FilterQuery(), metrics.FilterMode()),
		"system_metrics_filter": controlFilterJSON(system.Query(), system.Mode()),
		"focused_metric":        focused,
		"pending_input":         orNil(m.pendingInput()),
	}
}

func controlFilterJSON(query string, mode FilterMatchMode) map[string]any {
	return map[string]any{"query": query, "mode": mode.String()}
}
