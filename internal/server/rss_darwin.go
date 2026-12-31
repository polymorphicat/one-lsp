//go:build darwin && cgo

package server

/*
#include <mach/mach.h>

// getrusage on Darwin reports the high-water mark. Ask the current task
// instead so memory can decrease after a collection or a classpath reload.
static unsigned long long one_lsp_resident_bytes(void) {
	mach_task_basic_info_data_t info;
	mach_msg_type_number_t count = MACH_TASK_BASIC_INFO_COUNT;
	if (task_info(mach_task_self(), MACH_TASK_BASIC_INFO, (task_info_t)&info, &count) != KERN_SUCCESS)
		return 0;
	return info.resident_size;
}
*/
import "C"

func residentBytes() uint64 { return uint64(C.one_lsp_resident_bytes()) }
