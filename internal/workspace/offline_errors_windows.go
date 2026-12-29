//go:build fons_recovery && fons_data && fons_web && windows

package workspace

import "golang.org/x/sys/windows"

var mediaErrors = []mediaError{
	{"RESOURCE_EXHAUSTED", "recovery.storage-limit", []error{windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL, windows.ERROR_DISK_QUOTA_EXCEEDED, windows.ERROR_FILE_TOO_LARGE}},
	{"NOT_READY", "recovery.io", []error{windows.ERROR_IO_DEVICE, windows.ERROR_READ_FAULT, windows.ERROR_WRITE_FAULT, windows.ERROR_CRC, windows.ERROR_WRITE_PROTECT}},
}
