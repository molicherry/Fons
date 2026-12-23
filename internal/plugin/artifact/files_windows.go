//go:build fons_wasm && windows

package artifact

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/wasm"
	"golang.org/x/sys/windows"
)

// Work only on local drive paths. Prefix after path validation to support
// long names without device paths, ADS syntax or Win32 name normalization.
func localName(path string) (*uint16, error) {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.Contains(path[2:], ":") {
		return nil, badIntegrity()
	}
	for _, component := range strings.Split(path[3:], `\`) {
		if strings.HasSuffix(component, ".") || strings.HasSuffix(component, " ") {
			return nil, badIntegrity()
		}
	}
	drive, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return nil, badIntegrity()
	}
	return windows.UTF16PtrFromString(`\\?\` + path)
}

// Hold the directory without delete sharing until all descendants are read.
// Every child has a fixed protocol name and is independently opened without
// following reparse points. A file with multiple links or streams is invalid.
func openEntry(path string, dir bool) (*os.File, error) {
	name, err := localName(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, badIntegrity()
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir ||
		!dir && (info.NumberOfLinks != 1 || !defaultStreamOnly(h)) {
		_ = windows.CloseHandle(h)
		return nil, badIntegrity()
	}
	return os.NewFile(uintptr(h), path), nil
}

func defaultStreamOnly(h windows.Handle) bool {
	// FILE_STREAM_INFO contains the next offset, UTF-16 byte length, two
	// LARGE_INTEGERs, then the stream name. A truncated list also fails.
	var buf [128]byte
	if windows.GetFileInformationByHandleEx(h, windows.FileStreamInfo, &buf[0], uint32(len(buf))) != nil ||
		binary.LittleEndian.Uint32(buf[:]) != 0 || binary.LittleEndian.Uint32(buf[4:]) != 14 {
		return false
	}
	return string(buf[24:38]) == ":\x00:\x00$\x00D\x00A\x00T\x00A\x00"
}

func Read(ctx context.Context, profile Profile, id, release, path string) (*Bundle, error) {
	if !ValidID(id) || !ValidRelease(release) {
		return nil, badManifest()
	}
	root, err := openEntry(path, true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := make(map[string][]byte, 6)
	if err = readDir(ctx, root, "", files); err != nil {
		return nil, err
	}
	return validate(profile, id, release, files)
}

func readDir(ctx context.Context, dir *os.File, prefix string, files map[string][]byte) error {
	names, err := dir.Readdirnames(7)
	if err != nil || len(names) > 6 {
		return badIntegrity()
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		key := prefix + name
		limit := maxMetadata
		switch key {
		case "contracts":
		case entry:
			limit = wasm.MaxModuleBytes
		case manifestName, integrityName, inputSchema, outputSchema, configSchema:
		default:
			return badIntegrity()
		}
		f, err := openEntry(filepath.Join(dir.Name(), name), key == "contracts")
		if err != nil {
			return err
		}
		if key == "contracts" {
			err = readDir(ctx, f, "contracts/", files)
			_ = f.Close()
			if err != nil {
				return err
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
		_ = f.Close()
		if err != nil || len(data) > limit || files[key] != nil {
			return badIntegrity()
		}
		files[key] = data
	}
	return nil
}

func createPrivateDir(path string) error {
	name, err := localName(path)
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	// Set the owner explicitly even for processes whose token would
	// otherwise make BUILTIN\Administrators the default owner.
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%sD:P(A;OICI;FA;;;%s)(A;OICI;FA;;;SY)", sid, sid))
	if err != nil {
		return err
	}
	return windows.CreateDirectory(name, &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd})
}

func privateDir(path string) error {
	deny := fault.New("FORBIDDEN", "plugin.private-directory")
	d, err := openEntry(path, true)
	if err != nil {
		return deny
	}
	defer d.Close()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return deny
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(d.Fd()), windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return deny
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return deny
	}
	flags, _, err := sd.Control()
	if err != nil || flags&windows.SE_DACL_PROTECTED == 0 {
		return deny
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 2 {
		return deny
	}
	account, system := false, false
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
			ace.Header.AceFlags != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE {
			return deny
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if sid.Equals(user.User.Sid) {
			account = true
		}
		if sid.IsWellKnown(windows.WinLocalSystemSid) {
			system = true
		}
	}
	if !account || !system {
		return deny
	}
	return nil
}

// Enforce NTFS on the actual opened directory, not just its drive letter.
// Fail closed if the volume cannot confirm the flush.
func syncDirectory(path string) error {
	name, err := localName(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return badIntegrity()
	}
	var fs [32]uint16
	if err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))); err != nil ||
		windows.UTF16ToString(fs[:]) != "NTFS" {
		return fault.New("UNSUPPORTED_VERSION", "plugin.volume")
	}
	if err := windows.FlushFileBuffers(h); err != nil {
		return errors.Join(fault.New("UNSUPPORTED_VERSION", "plugin.directory-flush"), err)
	}
	return nil
}

func publishDirectory(stage, dest string) error {
	src, err := localName(stage)
	if err != nil {
		return err
	}
	dst, err := localName(dest)
	if err != nil {
		return err
	}
	// Never request COPY_ALLOWED or REPLACE_EXISTING. Cross-volume moves
	// fail. The subsequent parent flush is part of the publication.
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_WRITE_THROUGH)
}
