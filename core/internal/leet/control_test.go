package leet_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/leet"
	"github.com/wandb/wandb/core/internal/observability"
)

const (
	controlRunA = "run-20250731_170601-aaaaaaaa"
	controlRunB = "run-20250731_170602-bbbbbbbb"
	controlRunC = "run-20250731_170603-cccccccc"
)

// newControlModel opens a workspace on wandbDir with three runs, two of
// them with a preloaded Run record. The newest, controlRunC, is selected.
func newControlModel(t *testing.T, wandbDir string) *leet.Model {
	t.Helper()
	logger := observability.NewNoOpLogger()
	cfg := leet.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), logger)
	m := leet.NewModel(leet.ModelParams{
		Backend: leet.NewLocalWorkspaceBackend(wandbDir, logger),
		Config:  cfg,
		Logger:  logger,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(leet.WorkspaceRunDiscoveryMsg{
		RunKeys: []string{controlRunC, controlRunB, controlRunA}})
	m.Update(leet.WorkspaceRunOverviewPreloadedMsg{
		RunKey: controlRunA, Run: &leet.RunMsg{ID: "aaaaaaaa", DisplayName: "resnet-a"}})
	m.Update(leet.WorkspaceRunOverviewPreloadedMsg{
		RunKey: controlRunB, Run: &leet.RunMsg{ID: "bbbbbbbb", DisplayName: "vit-b"}})
	return m
}

// control sends one request to the model and returns its reply and the
// command the model issued for it.
func control(m *leet.Model, method, params string) (leet.ControlReply, tea.Cmd) {
	reply := make(chan leet.ControlReply, 1)
	_, cmd := m.Update(
		leet.ControlMsg{Method: method, Params: json.RawMessage(params), Reply: reply})
	return <-reply, cmd
}

func TestControl_BusyWhileTypingAFilter(t *testing.T) {
	m := newControlModel(t, t.TempDir())
	m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})

	reply, _ := control(m, "runs.select", `{"filter": "name:resnet"}`)
	require.NotNil(t, reply.Err)
	require.Equal(t, -32001, reply.Err.Code)
	require.Contains(t, reply.Err.Message, "filter")

	reply, _ = control(m, "status", "")
	require.Nil(t, reply.Err)
	require.Equal(t, "filter", reply.Result.(map[string]any)["pending_input"])
}

func TestControl_RestartStopsWaiting(t *testing.T) {
	logger := observability.NewNoOpLogger()
	m := leet.NewModel(leet.ModelParams{
		Backend: leet.NewLocalWorkspaceBackend(t.TempDir(), logger),
		Control: make(chan leet.ControlMsg),
		Config:  leet.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), logger),
		Logger:  logger,
	})
	wait := m.TestWaitForControl()

	m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModAlt})
	require.Nil(t, wait())
}

// serveControl runs ServeControl with a channel whose requests a goroutine
// answers with {"ok": true}, and returns a function that stops it and
// waits for its cleanup.
func serveControl(t *testing.T, wandbDir string) (stop func()) {
	t.Helper()
	t.Setenv("WANDB_CONFIG_DIR", t.TempDir())

	ctrl := make(chan leet.ControlMsg)
	go func() {
		for msg := range ctrl {
			msg.Reply <- leet.ControlReply{Result: map[string]any{"ok": true}}
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		leet.ServeControl(ctx, wandbDir, ctrl, observability.NewNoOpLogger())
	}()
	return func() {
		cancel()
		<-done
		close(ctrl)
	}
}

// waitForLock polls the lock file of wandbDir until it names pid.
func waitForLock(t *testing.T, wandbDir string, pid int) map[string]any {
	t.Helper()
	path := filepath.Join(wandbDir, ".wandb-leet.lock")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var lock map[string]any
		if data, err := os.ReadFile(path); err == nil &&
			json.Unmarshal(data, &lock) == nil && lock["pid"] == float64(pid) {
			return lock
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no lock for pid %d in %s", pid, wandbDir)
	return nil
}

func TestServeControl_AnswersAndCleansUp(t *testing.T) {
	wandbDir := t.TempDir()
	stale := staleLock(t, math.MaxInt32)
	require.NoError(t,
		os.WriteFile(filepath.Join(wandbDir, ".wandb-leet.lock"), []byte(stale), 0o600))

	stop := serveControl(t, wandbDir)
	lock := waitForLock(t, wandbDir, os.Getpid())

	var out bytes.Buffer
	err := leet.SessionRequest(wandbDir, `{"jsonrpc":"2.0","id":7,"method":"status"}`, &out)
	require.NoError(t, err)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":7,"result":{"ok":true}}`, out.String())

	err = leet.SessionRequest(wandbDir, `{"jsonrpc":"2.0","id":7,"method":"other"}`, &out)
	require.ErrorContains(t, err, `unknown method "other"`)

	stop()
	_, err = os.Stat(filepath.Join(wandbDir, ".wandb-leet.lock"))
	require.ErrorIs(t, err, os.ErrNotExist)
	if sock, ok := strings.CutPrefix(lock["address"].(string), "unix:"); ok {
		_, err = os.Stat(sock)
		require.ErrorIs(t, err, os.ErrNotExist)
	}

	err = leet.SessionRequest(wandbDir, `{"jsonrpc":"2.0","id":8,"method":"status"}`, &out)
	require.ErrorContains(t, err, "no LEET is showing")
}

// staleLock is a lock file naming pid and a socket that does not exist.
func staleLock(t *testing.T, pid int) string {
	t.Helper()
	return fmt.Sprintf(
		`{"pid": %d, "address": "unix:%s", "token": null, "started": "2026-01-01T00:00:00Z"}`,
		pid, filepath.Join(t.TempDir(), "gone.sock"))
}
