package leet

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// writableRunFiles lists run logs open for writing by a service we own.
func writableRunFiles(pid int32) []string {
	dir := fmt.Sprintf("/proc/%d", pid)
	var stat syscall.Stat_t
	if syscall.Stat(dir, &stat) != nil || int(stat.Uid) != os.Getuid() {
		return nil
	}
	fds, err := os.ReadDir(dir + "/fd")
	if err != nil {
		return nil
	}
	var paths []string
	for _, fd := range fds {
		path, err := os.Readlink(dir + "/fd/" + fd.Name())
		if err == nil && isRunFile(path) && openedForWriting(dir+"/fdinfo/"+fd.Name()) {
			paths = append(paths, path)
		}
	}
	return paths
}

func openedForWriting(fdinfo string) bool {
	data, err := os.ReadFile(fdinfo)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		if flags, ok := strings.CutPrefix(line, "flags:"); ok {
			v, err := strconv.ParseUint(strings.TrimSpace(flags), 8, 32)
			return err == nil && v&syscall.O_ACCMODE != syscall.O_RDONLY
		}
	}
	return false
}

const runReadFlags = syscall.O_NONBLOCK | syscall.O_NOFOLLOW
