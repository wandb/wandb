package leet

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

// SymonRun is a live run and the resource use of its client's process tree.
// Runs sharing a service share the same totals.
type SymonRun struct {
	Path       string
	Since      time.Time
	TreePID    int32
	CPUPercent float64
	RSS        uint64
	file       os.FileInfo
	progress   *runProgress
}

// sampleLiveRuns uses the sidecar's process snapshot. Only wandb-core
// processes need a file descriptor lookup, and only writable logs count.
func sampleLiveRuns(procs []*spb.ProcessStats) []SymonRun {
	var runs []SymonRun
	for _, proc := range procs {
		if proc.Name != "wandb-core" {
			continue
		}
		for _, path := range writableRunFiles(proc.Pid) {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			// A detached service may have been reparented to init.
			root := proc.ParentPid
			if root <= 1 {
				root = proc.Pid
			}
			runs = append(runs, SymonRun{
				file:    info,
				Path:    path,
				Since:   parseRunDirTimestamp(filepath.Base(filepath.Dir(path))),
				TreePID: root,
			})
		}
	}
	if len(runs) == 0 {
		return nil
	}
	attributeRunCosts(runs, procs)
	slices.SortFunc(runs, func(a, b SymonRun) int {
		return cmp.Or(b.Since.Compare(a.Since), strings.Compare(a.Path, b.Path))
	})
	return slices.CompactFunc(runs, func(a, b SymonRun) bool { return a.Path == b.Path })
}

func isRunFile(path string) bool {
	return strings.HasSuffix(path, ".wandb") && strings.HasPrefix(filepath.Base(path), "run-")
}

func attributeRunCosts(runs []SymonRun, procs []*spb.ProcessStats) {
	byPID := make(map[int32]*spb.ProcessStats, len(procs))
	children := make(map[int32][]int32)
	for _, proc := range procs {
		byPID[proc.Pid] = proc
		children[proc.ParentPid] = append(children[proc.ParentPid], proc.Pid)
	}
	// Each root is charged once, even if the service has several logs open.
	totals := make(map[int32]*SymonRun)
	for i := range runs {
		run := &runs[i]
		if cost, ok := totals[run.TreePID]; ok {
			run.CPUPercent, run.RSS = cost.CPUPercent, cost.RSS
			continue
		}
		pending := []int32{run.TreePID}
		seen := make(map[int32]bool)
		for len(pending) > 0 {
			pid := pending[0]
			pending = pending[1:]
			if seen[pid] {
				continue
			}
			seen[pid] = true
			if proc := byPID[pid]; proc != nil {
				run.CPUPercent += proc.CpuPercent
				run.RSS += proc.RssBytes
			}
			pending = append(pending, children[pid]...)
		}
		totals[run.TreePID] = run
	}
}
