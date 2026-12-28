package leet

import (
	"os"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// Darwin's sys/proc_info.h. Only the open flags and path in
// vnode_fdinfowithpath are needed.
type procFDInfo struct {
	fd   int32
	kind uint32
}

type vnodeFDInfoWithPath struct {
	flags uint32
	_     [20]byte  // rest of proc_fileinfo
	_     [152]byte // vnode_info
	path  [1024]byte
}

var (
	procPIDInfo   func(pid, flavor int32, arg uint64, buffer unsafe.Pointer, size int32) int32
	procPIDFDInfo func(pid, fd, flavor int32, buffer unsafe.Pointer, size int32) int32
	loadLibproc   = sync.OnceFunc(func() {
		purego.RegisterLibFunc(&procPIDInfo, purego.RTLD_DEFAULT, "proc_pidinfo")
		purego.RegisterLibFunc(&procPIDFDInfo, purego.RTLD_DEFAULT, "proc_pidfdinfo")
	})
)

// writableRunFiles lists run logs open for writing by a service we own.
func writableRunFiles(pid int32) []string {
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", int(pid))
	if err != nil || int(proc.Eproc.Ucred.Uid) != os.Getuid() {
		return nil
	}

	const (
		listFDs   = 1 // PROC_PIDLISTFDS
		vnodePath = 2 // PROC_PIDFDVNODEPATHINFO
		vnode     = 1 // PROX_FDTYPE_VNODE
		fwrite    = 0x2
		fdSize    = int32(unsafe.Sizeof(procFDInfo{}))
	)
	loadLibproc()
	size := procPIDInfo(pid, listFDs, 0, nil, 0)
	if size <= 0 {
		return nil
	}
	fds := make([]procFDInfo, size/fdSize+16)
	size = procPIDInfo(pid, listFDs, 0, unsafe.Pointer(&fds[0]), int32(len(fds))*fdSize)
	if size <= 0 {
		return nil
	}
	var paths []string
	var info vnodeFDInfoWithPath
	const want = int32(unsafe.Sizeof(info))
	for _, fd := range fds[:size/fdSize] {
		if fd.kind != vnode {
			continue
		}
		n := procPIDFDInfo(pid, fd.fd, vnodePath, unsafe.Pointer(&info), want)
		if n == want && info.flags&fwrite != 0 {
			if path := unix.ByteSliceToString(info.path[:]); isRunFile(path) {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

const runReadFlags = unix.O_NONBLOCK | unix.O_NOFOLLOW
