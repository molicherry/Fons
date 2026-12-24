//go:build fons_recovery && fons_data && fons_web && linux

package workspace

import "golang.org/x/sys/unix"

var mediaErrors = []mediaError{
	{"RESOURCE_EXHAUSTED", "recovery.storage-limit", []error{unix.ENOSPC, unix.EDQUOT, unix.EFBIG}},
	{"NOT_READY", "recovery.io", []error{unix.EIO, unix.EROFS}},
}
