//go:build windows

package browserpdf

import (
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// places are asked from Windows, not read from the environment, which a caller can change.
func places() []string {
	var out []string
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_LocalAppData} {
		dir, err := windows.KnownFolderPath(id, 0)
		if err != nil {
			continue // a folder this Windows does not have holds no browser
		}
		for _, p := range []string{`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`, `Chromium\Application\chrome.exe`} {
			out = append(out, filepath.Join(dir, p))
		}
	}
	return out
}

// fileVersion is the version in the resources of the program file: started with --version, the browser prints nothing here.
func fileVersion(path string) string {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return ""
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return ""
	}
	var v *windows.VS_FIXEDFILEINFO
	n := uint32(unsafe.Sizeof(*v))
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\`, unsafe.Pointer(&v), &n); err != nil || v == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.%d", v.FileVersionMS>>16, v.FileVersionMS&0xffff, v.FileVersionLS>>16, v.FileVersionLS&0xffff)
}
