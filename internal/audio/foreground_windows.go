//go:build windows

package audio

import (
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows limits how many callbacks a process may create, so the child-window
// callback is created once and fed through package state guarded by fgMu.
var (
	fgMu       sync.Mutex
	fgOwnerPID uint32
	fgFound    map[uint32]bool
	fgCallback = windows.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err == nil && pid != 0 && pid != fgOwnerPID {
			fgFound[pid] = true
		}
		return 1 // continue enumeration
	})
)

// ForegroundProcessNames returns the executable names of the foreground
// window's process and of any other processes owning its child windows.
// The latter matters for apps hosted in a container process, such as UWP
// apps inside ApplicationFrameHost.exe.
func ForegroundProcessNames() []string {
	hwnd := windows.GetForegroundWindow()
	if hwnd == 0 {
		return nil
	}
	var owner uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &owner); err != nil || owner == 0 {
		return nil
	}

	fgMu.Lock()
	fgOwnerPID = owner
	fgFound = map[uint32]bool{}
	windows.EnumChildWindows(hwnd, fgCallback, unsafe.Pointer(nil))
	pids := fgFound
	fgFound = nil
	fgMu.Unlock()

	var names []string
	seen := map[string]bool{}
	add := func(pid uint32) {
		if n := processName(pid); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, strings.ToLower(n))
		}
	}
	add(owner)
	for pid := range pids {
		add(pid)
	}
	return names
}
