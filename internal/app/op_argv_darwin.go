//go:build darwin

package app

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

// KERN_PROCARGS2 retains argv boundaries, unlike ps's flattened command text.
// This fixed read is called only after the collector verifies the current UID
// and executable. The returned block may include environment bytes on macOS;
// decodeProcessArgv stops at argc, and the whole temporary block is cleared.
func readOPArgv(pid int) ([]string, error) {
	if pid <= 0 || pid > 2147483647 {
		return nil, errors.New("invalid process ID")
	}
	mib := [3]int32{1, 49, int32(pid)} // CTL_KERN, KERN_PROCARGS2, PID
	var size uintptr
	_, _, errno := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), 3, 0, uintptr(unsafe.Pointer(&size)), 0, 0)
	if errno != 0 || size < 5 || size > processArgvLimit {
		return nil, errors.New("process arguments unavailable or oversized")
	}
	// Fixed upper bound also handles growth between the size/read calls. A full
	// buffer is rejected because a truncated kernel response can lack its prefix.
	data := make([]byte, processArgvLimit)
	defer clear(data)
	size = uintptr(len(data))
	_, _, errno = syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), 3, uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)), 0, 0)
	runtime.KeepAlive(mib)
	runtime.KeepAlive(data)
	if errno != 0 || size < 5 || size >= uintptr(len(data)) {
		return nil, errors.New("process arguments unavailable or truncated")
	}
	return decodeProcessArgv(data[:size])
}
