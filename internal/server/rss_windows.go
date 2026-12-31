package server

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// WorkingSetSize includes resident native parser pages as well as the Go heap.
var getProcessMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

func residentBytes() uint64 {
	var counters struct {
		size, faults               uint32
		peakWorkingSet, workingSet uintptr
		other                      [6]uintptr
	}
	counters.size = uint32(unsafe.Sizeof(counters))
	ok, _, _ := getProcessMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&counters)), uintptr(counters.size))
	if ok == 0 {
		return 0
	}
	return uint64(counters.workingSet)
}
