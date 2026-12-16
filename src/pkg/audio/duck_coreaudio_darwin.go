//go:build darwin && cgo

package audio

/*
#cgo LDFLAGS: -framework CoreAudio -framework CoreFoundation
#include <CoreAudio/CoreAudio.h>
#include <stdbool.h>

static AudioDeviceID fhDefaultOutputDevice(void) {
	AudioObjectPropertyAddress addr = {
		kAudioHardwarePropertyDefaultOutputDevice,
		kAudioObjectPropertyScopeGlobal,
		0
	};
	AudioDeviceID dev = kAudioObjectUnknown;
	UInt32 size = sizeof(dev);
	if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &size, &dev) != noErr) {
		return kAudioObjectUnknown;
	}
	return dev;
}

static bool fhConvertVolume(AudioObjectPropertySelector selector, float *value) {
	AudioDeviceID dev = fhDefaultOutputDevice();
	if (dev == kAudioObjectUnknown) {
		return false;
	}
	// Prefer a channel element; some devices only expose the master element.
	UInt32 elements[] = {1, 2, 0};
	for (unsigned i = 0; i < sizeof(elements) / sizeof(elements[0]); i++) {
		AudioObjectPropertyAddress addr = {
			selector,
			kAudioObjectPropertyScopeOutput,
			elements[i]
		};
		float out = *value;
		UInt32 size = sizeof(out);
		if (AudioObjectGetPropertyData(dev, &addr, 0, NULL, &size, &out) == noErr) {
			*value = out;
			return true;
		}
	}
	return false;
}

static bool fhScalarToDB(float *value) {
	return fhConvertVolume(kAudioDevicePropertyVolumeScalarToDecibels, value);
}

static bool fhDBToScalar(float *value) {
	return fhConvertVolume(kAudioDevicePropertyVolumeDecibelsToScalar, value);
}
*/
import "C"

// coreAudioScalarToDB converts the 0..1 output volume scalar of the current
// default output device to dB using the device's own volume curve.
func coreAudioScalarToDB(scalar float32) (float32, bool) {
	v := C.float(scalar)
	if !bool(C.fhScalarToDB(&v)) {
		return 0, false
	}
	return float32(v), true
}

// coreAudioDBToScalar converts dB back to the output volume scalar of the
// current default output device.
func coreAudioDBToScalar(db float32) (float32, bool) {
	v := C.float(db)
	if !bool(C.fhDBToScalar(&v)) {
		return 0, false
	}
	return float32(v), true
}
