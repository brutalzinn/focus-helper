//go:build windows && amd64

package audio

import (
	"fmt"
	"log"
	"math"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// COM/GUID values from the Windows Core Audio headers.
type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidMMDeviceEnumerator  = comGUID{0xBCDE0395, 0xE52F, 0x467C, [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator   = comGUID{0xA95664D2, 0x9614, 0x4F35, [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioSessionManager2 = comGUID{0x77AA99A0, 0x1BD6, 0x484F, [8]byte{0x8B, 0xC7, 0x2C, 0x65, 0x4C, 0x9A, 0x9B, 0x6F}}
	iidIAudioSessionControl2 = comGUID{0xBFB7FF88, 0x7239, 0x4FC9, [8]byte{0x8F, 0xA2, 0x07, 0xC9, 0x50, 0xBE, 0x9C, 0x6D}}
	iidISimpleAudioVolume    = comGUID{0x87CE5498, 0x68D6, 0x44E5, [8]byte{0x92, 0x15, 0x6D, 0xA4, 0x7E, 0xF8, 0x83, 0xD8}}
)

const (
	clsctxAll           = 0x17
	coinitMultithreaded = 0x0
	eRender             = 0
	eConsole            = 0
	sessionStateActive  = 1
)

var (
	modOle32             = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
)

// COM vtable indices (IUnknown occupies 0..2).
const (
	idxQueryInterface = 0
	idxRelease        = 2

	idxEnumeratorGetDefaultEndpoint = 4
	idxDeviceActivate               = 3
	idxManagerGetSessionEnumerator  = 5
	idxEnumeratorGetCount           = 3
	idxEnumeratorGetSession         = 4
	idxControlGetState              = 3
	idxControl2GetProcessID         = 14
	idxSimpleVolumeSetMasterVolume  = 3
	idxSimpleVolumeGetMasterVolume  = 4
	idxSimpleVolumeSetMute          = 5
	idxSimpleVolumeGetMute          = 6
)

func comMethod(obj unsafe.Pointer, index uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	return *(*uintptr)(unsafe.Add(vtbl, index*unsafe.Sizeof(uintptr(0))))
}

func comCall(obj unsafe.Pointer, index uintptr, args ...uintptr) uintptr {
	callArgs := make([]uintptr, 0, len(args)+1)
	callArgs = append(callArgs, uintptr(obj))
	callArgs = append(callArgs, args...)
	hr, _, _ := syscall.SyscallN(comMethod(obj, index), callArgs...)
	return hr
}

func comRelease(obj unsafe.Pointer) {
	if obj == nil {
		return
	}
	_, _, _ = syscall.SyscallN(comMethod(obj, idxRelease), uintptr(obj))
}

func comQueryInterface(obj unsafe.Pointer, iid *comGUID, out *unsafe.Pointer) error {
	hr := comCall(obj, idxQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(out)))
	if hr != 0 {
		return fmt.Errorf("QueryInterface: HRESULT 0x%08X", uint32(hr))
	}
	return nil
}

// comSetMasterVolume uses syscall.SyscallN, whose Windows implementation copies
// each argument word into both the integer register and the matching XMM
// register. Passing the float32 bits as the second argument therefore sets
// XMM1 as the x64 COM calling convention requires.
func comSetMasterVolume(vol unsafe.Pointer, level float32) error {
	hr, _, _ := syscall.SyscallN(comMethod(vol, idxSimpleVolumeSetMasterVolume),
		uintptr(vol), uintptr(math.Float32bits(level)), 0)
	if hr != 0 {
		return fmt.Errorf("SetMasterVolume: HRESULT 0x%08X", uint32(hr))
	}
	return nil
}

func comGetMasterVolume(vol unsafe.Pointer) (float32, error) {
	var level float32
	hr := comCall(vol, idxSimpleVolumeGetMasterVolume, uintptr(unsafe.Pointer(&level)))
	if hr != 0 {
		return 0, fmt.Errorf("GetMasterVolume: HRESULT 0x%08X", uint32(hr))
	}
	return level, nil
}

func comSetMute(vol unsafe.Pointer, muted bool) error {
	mute := uintptr(0)
	if muted {
		mute = 1
	}
	hr := comCall(vol, idxSimpleVolumeSetMute, mute, 0)
	if hr != 0 {
		return fmt.Errorf("SetMute: HRESULT 0x%08X", uint32(hr))
	}
	return nil
}

func comGetMute(vol unsafe.Pointer) (bool, error) {
	// Windows BOOL is a 32-bit integer, not a Go byte-sized bool.
	var mute int32
	hr := comCall(vol, idxSimpleVolumeGetMute, uintptr(unsafe.Pointer(&mute)))
	if hr != 0 {
		return false, fmt.Errorf("GetMute: HRESULT 0x%08X", uint32(hr))
	}
	return mute != 0, nil
}

type savedSession struct {
	vol          unsafe.Pointer
	origVolume   float32
	origMuted    bool
	changeVolume bool
	changeMute   bool
}

type windowsDucker struct {
	mu       sync.Mutex
	locked   bool
	comInit  bool
	sessions []savedSession
}

func newAudioDucker() audioDucker {
	return &windowsDucker{}
}

func (d *windowsDucker) Begin() {
	d.mu.Lock()
	defer d.mu.Unlock()
	runtime.LockOSThread()
	d.locked = true

	hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
	switch uint32(hr) {
	case 0, 1: // S_OK, S_FALSE
		d.comInit = true
	case 0x80010106: // RPC_E_CHANGED_MODE: COM already initialized on this thread
	default:
		log.Printf("audio duck: CoInitializeEx failed: HRESULT 0x%08X", uint32(hr))
		d.unlock()
		return
	}

	if err := d.duckOtherSessions(uint32(os.Getpid())); err != nil {
		log.Printf("audio duck: %v", err)
	}
}

func (d *windowsDucker) PlaybackGain() float64 {
	return 1
}

func (d *windowsDucker) PlaybackStarted(pid int) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if pid <= 0 || !d.locked {
		return
	}
	deadline := time.Now().Add(400 * time.Millisecond)
	for {
		found, err := d.maximizePIDSessions(uint32(pid))
		if err != nil {
			log.Printf("audio duck: maximizing player %d: %v", pid, err)
			return
		}
		if found || time.Now().After(deadline) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func (d *windowsDucker) Restore() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.sessions) - 1; i >= 0; i-- {
		s := d.sessions[i]
		if s.vol == nil {
			continue
		}
		if s.changeVolume {
			if err := comSetMasterVolume(s.vol, s.origVolume); err != nil {
				log.Printf("audio duck: restore volume failed: %v", err)
			}
		}
		if s.changeMute {
			if err := comSetMute(s.vol, s.origMuted); err != nil {
				log.Printf("audio duck: restore mute failed: %v", err)
			}
		}
		comRelease(s.vol)
	}
	d.sessions = nil

	if d.comInit {
		procCoUninitialize.Call()
		d.comInit = false
	}
	d.unlock()
}

func (d *windowsDucker) unlock() {
	if d.locked {
		runtime.UnlockOSThread()
		d.locked = false
	}
}

// duckOtherSessions lowers every active audio session except focus-helper's
// own process to duckVolume. focus-helper's own session is set to maximum.
func (d *windowsDucker) duckOtherSessions(selfPID uint32) error {
	enumerator, device, manager, sessionEnum, err := openSessionEnumerator()
	if err != nil {
		return err
	}
	defer comRelease(sessionEnum)
	defer comRelease(manager)
	defer comRelease(device)
	defer comRelease(enumerator)

	var count int32
	if hr := comCall(sessionEnum, idxEnumeratorGetCount, uintptr(unsafe.Pointer(&count))); hr != 0 {
		return fmt.Errorf("GetCount: HRESULT 0x%08X", uint32(hr))
	}
	for i := int32(0); i < count; i++ {
		var control unsafe.Pointer
		if hr := comCall(sessionEnum, idxEnumeratorGetSession, uintptr(i), uintptr(unsafe.Pointer(&control))); hr != 0 {
			continue
		}
		d.handleSession(control, selfPID)
		comRelease(control)
	}
	return nil
}

func (d *windowsDucker) handleSession(control unsafe.Pointer, selfPID uint32) {
	var control2 unsafe.Pointer
	if err := comQueryInterface(control, &iidIAudioSessionControl2, &control2); err != nil {
		return
	}
	defer comRelease(control2)

	var pid uint32
	if hr := comCall(control2, idxControl2GetProcessID, uintptr(unsafe.Pointer(&pid))); hr != 0 {
		return
	}
	var state uint32
	if hr := comCall(control, idxControlGetState, uintptr(unsafe.Pointer(&state))); hr != 0 {
		return
	}
	// Inactive/expired sessions are not playing; leave their mixer levels alone.
	if state != sessionStateActive {
		return
	}

	var vol unsafe.Pointer
	if err := comQueryInterface(control, &iidISimpleAudioVolume, &vol); err != nil {
		return
	}

	if pid == selfPID {
		d.maximizeVolumeInterface(vol)
		return
	}

	origVolume, err := comGetMasterVolume(vol)
	if err != nil {
		comRelease(vol)
		return
	}
	if origVolume <= duckVolume {
		comRelease(vol)
		return
	}
	entry := savedSession{vol: vol, origVolume: origVolume, changeVolume: true}
	d.sessions = append(d.sessions, entry)
	if err := comSetMasterVolume(vol, duckVolume); err != nil {
		log.Printf("audio duck: lowering session %d: %v", pid, err)
	}
}

// maximizeVolumeInterface sets a session's volume to 1.0 and unmutes it,
// remembering the old values so Restore can put them back.
func (d *windowsDucker) maximizeVolumeInterface(vol unsafe.Pointer) {
	origVolume, volErr := comGetMasterVolume(vol)
	origMuted, muteErr := comGetMute(vol)
	entry := savedSession{vol: vol, origVolume: origVolume, origMuted: origMuted}
	if volErr == nil && origVolume < 1.0 {
		entry.changeVolume = true
	}
	if muteErr == nil && origMuted {
		entry.changeMute = true
	}
	if !entry.changeVolume && !entry.changeMute {
		comRelease(vol)
		return
	}
	d.sessions = append(d.sessions, entry)
	if entry.changeVolume {
		if err := comSetMasterVolume(vol, 1.0); err != nil {
			log.Printf("audio duck: maximizing session: %v", err)
		}
	}
	if entry.changeMute {
		if err := comSetMute(vol, false); err != nil {
			log.Printf("audio duck: unmuting session: %v", err)
		}
	}
}

// maximizePIDSessions finds sessions owned by pid and sets them to maximum.
// It reports whether at least one session belonged to pid.
func (d *windowsDucker) maximizePIDSessions(pid uint32) (bool, error) {
	if pid == 0 {
		return true, nil
	}
	enumerator, device, manager, sessionEnum, err := openSessionEnumerator()
	if err != nil {
		return false, err
	}
	defer comRelease(sessionEnum)
	defer comRelease(manager)
	defer comRelease(device)
	defer comRelease(enumerator)

	var count int32
	if hr := comCall(sessionEnum, idxEnumeratorGetCount, uintptr(unsafe.Pointer(&count))); hr != 0 {
		return false, fmt.Errorf("GetCount: HRESULT 0x%08X", uint32(hr))
	}
	found := false
	for i := int32(0); i < count; i++ {
		var control unsafe.Pointer
		if hr := comCall(sessionEnum, idxEnumeratorGetSession, uintptr(i), uintptr(unsafe.Pointer(&control))); hr != 0 {
			continue
		}
		var control2 unsafe.Pointer
		if err := comQueryInterface(control, &iidIAudioSessionControl2, &control2); err != nil {
			comRelease(control)
			continue
		}
		var sessionPID uint32
		hr := comCall(control2, idxControl2GetProcessID, uintptr(unsafe.Pointer(&sessionPID)))
		comRelease(control2)
		if hr != 0 || sessionPID != pid {
			comRelease(control)
			continue
		}
		found = true
		var vol unsafe.Pointer
		if err := comQueryInterface(control, &iidISimpleAudioVolume, &vol); err == nil {
			d.maximizeVolumeInterface(vol)
		}
		comRelease(control)
	}
	return found, nil
}

func openSessionEnumerator() (enumerator, device, manager, sessionEnum unsafe.Pointer, err error) {
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
		0,
		clsctxAll,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
		uintptr(unsafe.Pointer(&enumerator)),
	)
	if hr != 0 {
		return nil, nil, nil, nil, fmt.Errorf("CoCreateInstance(MMDeviceEnumerator): HRESULT 0x%08X", uint32(hr))
	}

	if hr := comCall(enumerator, idxEnumeratorGetDefaultEndpoint,
		uintptr(eRender), uintptr(eConsole), uintptr(unsafe.Pointer(&device))); hr != 0 {
		comRelease(enumerator)
		return nil, nil, nil, nil, fmt.Errorf("GetDefaultAudioEndpoint: HRESULT 0x%08X", uint32(hr))
	}

	if hr, _, _ := syscall.SyscallN(comMethod(device, idxDeviceActivate),
		uintptr(device),
		uintptr(unsafe.Pointer(&iidIAudioSessionManager2)),
		uintptr(clsctxAll),
		0,
		uintptr(unsafe.Pointer(&manager)),
	); hr != 0 {
		comRelease(device)
		comRelease(enumerator)
		return nil, nil, nil, nil, fmt.Errorf("Activate(IAudioSessionManager2): HRESULT 0x%08X", uint32(hr))
	}

	if hr := comCall(manager, idxManagerGetSessionEnumerator, uintptr(unsafe.Pointer(&sessionEnum))); hr != 0 {
		comRelease(manager)
		comRelease(device)
		comRelease(enumerator)
		return nil, nil, nil, nil, fmt.Errorf("GetSessionEnumerator: HRESULT 0x%08X", uint32(hr))
	}
	return enumerator, device, manager, sessionEnum, nil
}
