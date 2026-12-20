//go:build darwin

package audio

import (
	"fmt"
	"log"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

const osascriptPath = "/usr/bin/osascript"

// macOS has no public per-application volume API, so ducking lowers the system
// output volume and compensates by boosting focus-helper's clip before playback.
// The compensation cannot be arbitrary: a limiter can add only about 6-8 dB of
// loudness to speech before crushing it, and the 0..100 system setting maps to
// different dB ranges on different devices (about 12 dB at 70% on Bluetooth,
// 19 dB at 70% on built-in speakers). So the system is lowered by a fixed
// ~6 dB instead of a fixed percentage, then the clip is boosted by that
// attenuation plus a small makeup for limiter compression.
const (
	macDuckDB             = 6.0
	macBoostMakeup        = 1.25
	macFallbackDuckRatio  = 0.85
	macFallbackDBPerPoint = 0.50
	maxMacClipGain        = 20.0
)

// macVolumeCurve converts between the 0..1 output volume scalar and dB for the
// current output device. It is nil-able for tests and when CoreAudio cannot
// answer (e.g. a headset without a device volume control).
type macVolumeCurve struct {
	scalarToDB func(float32) (float32, bool)
	dbToScalar func(float32) (float32, bool)
}

func defaultMacVolumeCurve() macVolumeCurve {
	return macVolumeCurve{scalarToDB: coreAudioScalarToDB, dbToScalar: coreAudioDBToScalar}
}

type commandRunner func(name string, args ...string) ([]byte, error)

var runDuckCommand commandRunner = func(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

type macVolumeSettings struct {
	Volume int
	Muted  bool
}

func macVolumeGetArgs() []string {
	return []string{
		"-e", "set s to get volume settings",
		"-e", `return ((output volume of s) as string) & "," & ((output muted of s) as string)`,
	}
}

func macVolumeSetArgs(volume int, muted bool) []string {
	mute := "false"
	if muted {
		mute = "true"
	}
	return []string{
		"-e", fmt.Sprintf("set volume output volume %d", volume),
		"-e", "set volume output muted " + mute,
	}
}

// parseMacVolumeSettings parses the "81,false" pair printed by our AppleScript.
func parseMacVolumeSettings(out string) (macVolumeSettings, error) {
	parts := strings.Split(strings.TrimSpace(out), ",")
	if len(parts) != 2 {
		return macVolumeSettings{}, fmt.Errorf("unexpected volume settings %q", strings.TrimSpace(out))
	}
	volume, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || volume < 0 || volume > 100 {
		return macVolumeSettings{}, fmt.Errorf("unexpected output volume %q", parts[0])
	}
	muted, err := strconv.ParseBool(strings.TrimSpace(parts[1]))
	if err != nil {
		return macVolumeSettings{}, fmt.Errorf("unexpected output muted %q", parts[1])
	}
	return macVolumeSettings{Volume: volume, Muted: muted}, nil
}

// macDuckSettings computes the ducked system volume and the matching clip gain
// that restores focus-helper's playback to the original loudness. It lowers the
// device by macDuckDB when the device's volume curve is known, which keeps the
// attenuation identical across speakers, HDMI and Bluetooth devices.
func macDuckSettings(saved macVolumeSettings, curve macVolumeCurve) (macVolumeSettings, float64) {
	if saved.Volume <= 0 {
		return macVolumeSettings{Volume: 0, Muted: false}, 1
	}

	target := int(math.Round(float64(saved.Volume) * macFallbackDuckRatio))
	if target >= saved.Volume {
		target = saved.Volume
	}
	attenuationDB := float64(saved.Volume-target) * macFallbackDBPerPoint

	if curve.scalarToDB != nil && curve.dbToScalar != nil {
		if savedDB, ok := curve.scalarToDB(float32(saved.Volume) / 100); ok {
			if targetScalar, ok := curve.dbToScalar(savedDB - macDuckDB); ok {
				v := int(math.Round(float64(targetScalar) * 100))
				if v < 0 {
					v = 0
				}
				if v > saved.Volume {
					v = saved.Volume
				}
				// Never round down to silence; fall back to the relative cut
				// when the device is already below its ducking range.
				if v > 0 && v < saved.Volume {
					if targetDB, ok := curve.scalarToDB(float32(v) / 100); ok && savedDB > targetDB {
						target = v
						attenuationDB = float64(savedDB - targetDB)
					}
				}
			}
		}
	}

	if target >= saved.Volume {
		target = saved.Volume
		attenuationDB = 0
	}
	gain := 1.0
	if attenuationDB > 0 {
		gain = math.Pow(10, attenuationDB*macBoostMakeup/20)
		if gain > maxMacClipGain {
			gain = maxMacClipGain
		}
	}
	return macVolumeSettings{Volume: target, Muted: false}, gain
}

// macVolumeFallback lowers the system output volume because macOS does not
// offer per-application ducking without special audio-capture permissions,
// then restores the exact previous volume and muted state.
type macVolumeFallback struct {
	mu     sync.Mutex
	active bool
	saved  macVolumeSettings
	gain   float64
	run    commandRunner
	curve  *macVolumeCurve
}

func (f *macVolumeFallback) runner() commandRunner {
	if f.run != nil {
		return f.run
	}
	return runDuckCommand
}

func (f *macVolumeFallback) start() {
	f.mu.Lock()
	defer f.mu.Unlock()
	run := f.runner()
	out, err := run(osascriptPath, macVolumeGetArgs()...)
	if err != nil {
		log.Printf("audio duck: cannot read macOS output volume: %v", err)
		return
	}
	saved, err := parseMacVolumeSettings(string(out))
	if err != nil {
		log.Printf("audio duck: %v", err)
		return
	}
	curve := defaultMacVolumeCurve()
	if f.curve != nil {
		curve = *f.curve
	}
	target, gain := macDuckSettings(saved, curve)
	if _, err := run(osascriptPath, macVolumeSetArgs(target.Volume, false)...); err != nil {
		log.Printf("audio duck: lowering macOS output volume: %v", err)
		return
	}
	f.saved = saved
	f.gain = gain
	f.active = true
}

func (f *macVolumeFallback) playbackGain() float64 {
	if f == nil {
		return 1
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.active && f.gain > 1 {
		return f.gain
	}
	return 1
}

func (f *macVolumeFallback) restore() {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.active {
		return
	}
	saved := f.saved
	f.active = false
	f.gain = 1
	if _, err := f.runner()(osascriptPath, macVolumeSetArgs(saved.Volume, saved.Muted)...); err != nil {
		log.Printf("audio duck: restoring macOS output volume: %v", err)
	}
}
