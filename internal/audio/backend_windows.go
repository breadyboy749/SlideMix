//go:build windows

package audio

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	ole "github.com/go-ole/go-ole"
	wca "github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"
)

// sFalse is the COM "success, but nothing to do" code (e.g. COM already initialised).
const sFalse = 1

// eventContext tags our own volume changes so other programs can tell them apart.
var eventContext = ole.NewGUID("{5c6a8f3e-2b47-4f0e-9a51-3d8e7c2b1a94}")

var procPropVariantClear = windows.NewLazySystemDLL("ole32.dll").NewProc("PropVariantClear")

// LockThread pins the calling goroutine to its OS thread and initialises COM
// on it. All Backend use must happen on that goroutine until unlock is called.
func LockThread() (unlock func(), err error) {
	runtime.LockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		var oe *ole.OleError
		if !errors.As(err, &oe) || oe.Code() != sFalse {
			runtime.UnlockOSThread()
			return nil, fmt.Errorf("initialise COM: %w", err)
		}
	}
	return func() {
		ole.CoUninitialize()
		runtime.UnlockOSThread()
	}, nil
}

type wasapiBackend struct {
	enum     *wca.IMMDeviceEnumerator
	releases []func() // COM objects held by the current snapshot
}

// New creates a WASAPI backend. Call it after LockThread, on the same goroutine.
func New() (Backend, error) {
	var enum *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &enum); err != nil {
		return nil, fmt.Errorf("create audio device enumerator: %w", err)
	}
	return &wasapiBackend{enum: enum}, nil
}

func (b *wasapiBackend) Close() error {
	b.releaseSnapshot()
	if b.enum != nil {
		b.enum.Release()
		b.enum = nil
	}
	return nil
}

func (b *wasapiBackend) releaseSnapshot() {
	for _, r := range b.releases {
		r()
	}
	b.releases = nil
}

func (b *wasapiBackend) Sessions() ([]Session, error) {
	b.releaseSnapshot()
	var out []Session

	// Default output device: "master". Without one there is nothing to control.
	var defOut *wca.IMMDevice
	if err := b.enum.GetDefaultAudioEndpoint(wca.ERender, wca.EConsole, &defOut); err != nil {
		return nil, fmt.Errorf("get default output device: %w", err)
	}
	master, err := b.endpointSession(defOut, KeyMaster, KindMaster)
	defOut.Release()
	if err != nil {
		return nil, err
	}
	out = append(out, master)

	// Default input device: "mic". Many PCs have none, which is fine.
	var defIn *wca.IMMDevice
	if err := b.enum.GetDefaultAudioEndpoint(wca.ECapture, wca.EConsole, &defIn); err == nil {
		if mic, err := b.endpointSession(defIn, KeyMic, KindMic); err == nil {
			out = append(out, mic)
		}
		defIn.Release()
	}

	var coll *wca.IMMDeviceCollection
	if err := b.enum.EnumAudioEndpoints(wca.EAll, wca.DEVICE_STATE_ACTIVE, &coll); err != nil {
		return nil, fmt.Errorf("list audio devices: %w", err)
	}
	defer coll.Release()

	var count uint32
	if err := coll.GetCount(&count); err != nil {
		return nil, fmt.Errorf("count audio devices: %w", err)
	}
	for i := uint32(0); i < count; i++ {
		var dev *wca.IMMDevice
		if err := coll.Item(i, &dev); err != nil {
			continue
		}
		out = append(out, b.deviceSessions(dev)...)
		dev.Release()
	}
	return out, nil
}

// deviceSessions returns the device itself (by friendly name) and, for
// output devices, every application session playing on it.
func (b *wasapiBackend) deviceSessions(dev *wca.IMMDevice) []Session {
	var out []Session

	if name := friendlyName(dev); name != "" {
		if s, err := b.endpointSession(dev, strings.ToLower(name), KindDevice); err == nil {
			out = append(out, s)
		}
	}

	disp, err := dev.QueryInterface(wca.IID_IMMEndpoint)
	if err != nil {
		return out
	}
	ep := (*wca.IMMEndpoint)(unsafe.Pointer(disp))
	var flow uint32
	err = ep.GetDataFlow(&flow)
	ep.Release()
	if err != nil || flow != wca.ERender {
		return out
	}

	return append(out, b.appSessions(dev)...)
}

func (b *wasapiBackend) appSessions(dev *wca.IMMDevice) []Session {
	var mgr *wca.IAudioSessionManager2
	if err := dev.Activate(wca.IID_IAudioSessionManager2, wca.CLSCTX_ALL, nil, &mgr); err != nil {
		return nil
	}
	defer mgr.Release()

	var se *wca.IAudioSessionEnumerator
	if err := mgr.GetSessionEnumerator(&se); err != nil {
		return nil
	}
	defer se.Release()

	var n int
	if err := se.GetCount(&n); err != nil {
		return nil
	}

	var out []Session
	for i := 0; i < n; i++ {
		if s := b.appSession(se, i); s != nil {
			out = append(out, s)
		}
	}
	return out
}

func (b *wasapiBackend) appSession(se *wca.IAudioSessionEnumerator, i int) Session {
	var ctl *wca.IAudioSessionControl
	if err := se.GetSession(i, &ctl); err != nil {
		return nil
	}
	defer ctl.Release()

	var state uint32
	if err := ctl.GetState(&state); err != nil || state == wca.AudioSessionStateExpired {
		return nil
	}

	disp, err := ctl.QueryInterface(wca.IID_IAudioSessionControl2)
	if err != nil {
		return nil
	}
	ctl2 := (*wca.IAudioSessionControl2)(unsafe.Pointer(disp))
	defer ctl2.Release()

	key, kind := "", KindApp
	if ctl2.IsSystemSoundsSession() == nil { // S_OK means "yes"
		key, kind = KeySystem, KindSystem
	} else {
		// GetProcessId may return AUDCLNT_S_NO_CURRENT_PROCESS for sessions
		// spanning several processes (e.g. UWP apps) yet still fill in the PID.
		var pid uint32
		_ = ctl2.GetProcessId(&pid)
		if pid == 0 {
			return nil
		}
		key = processName(pid)
		if key == "" {
			return nil
		}
	}

	disp, err = ctl2.QueryInterface(wca.IID_ISimpleAudioVolume)
	if err != nil {
		return nil
	}
	vol := (*wca.ISimpleAudioVolume)(unsafe.Pointer(disp))
	b.releases = append(b.releases, func() { vol.Release() })
	return &appSession{key: key, kind: kind, vol: vol}
}

func (b *wasapiBackend) endpointSession(dev *wca.IMMDevice, key string, kind Kind) (Session, error) {
	var vol *wca.IAudioEndpointVolume
	if err := dev.Activate(wca.IID_IAudioEndpointVolume, wca.CLSCTX_ALL, nil, &vol); err != nil {
		return nil, fmt.Errorf("open volume control for %q: %w", key, err)
	}
	b.releases = append(b.releases, func() { vol.Release() })
	return &endpointSession{key: key, kind: kind, vol: vol}, nil
}

// friendlyName returns e.g. "Speakers (Realtek(R) Audio)".
func friendlyName(dev *wca.IMMDevice) string {
	var ps *wca.IPropertyStore
	if err := dev.OpenPropertyStore(wca.STGM_READ, &ps); err != nil {
		return ""
	}
	defer ps.Release()

	var pv wca.PROPVARIANT
	if err := ps.GetValue(&wca.PKEY_Device_FriendlyName, &pv); err != nil {
		return ""
	}
	name := pv.String()
	procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
	return strings.TrimSpace(name)
}

// processName returns the lower-case executable name (e.g. "spotify.exe") of pid.
func processName(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:size])))
}

type endpointSession struct {
	key  string
	kind Kind
	vol  *wca.IAudioEndpointVolume
}

func (s *endpointSession) Key() string { return s.key }
func (s *endpointSession) Kind() Kind  { return s.kind }
func (s *endpointSession) SetVolume(v float32) error {
	if err := s.vol.SetMasterVolumeLevelScalar(clamp(v), eventContext); err != nil {
		return fmt.Errorf("set volume of %q: %w", s.key, err)
	}
	return nil
}

type appSession struct {
	key  string
	kind Kind
	vol  *wca.ISimpleAudioVolume
}

func (s *appSession) Key() string { return s.key }
func (s *appSession) Kind() Kind  { return s.kind }
func (s *appSession) SetVolume(v float32) error {
	if err := s.vol.SetMasterVolume(clamp(v), eventContext); err != nil {
		return fmt.Errorf("set volume of %q: %w", s.key, err)
	}
	return nil
}
