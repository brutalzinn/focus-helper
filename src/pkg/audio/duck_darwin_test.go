//go:build darwin

package audio

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"
)

func linearCurve(minDB float32) macVolumeCurve {
	return macVolumeCurve{
		scalarToDB: func(s float32) (float32, bool) { return minDB * (1 - s), true },
		dbToScalar: func(db float32) (float32, bool) { return 1 - db/minDB, true },
	}
}

func gainForDB(db float64) float64 {
	return math.Pow(10, db*macBoostMakeup/20)
}

func TestParseMacVolumeSettings(t *testing.T) {
	cases := []struct {
		in      string
		want    macVolumeSettings
		wantErr bool
	}{
		{"81,false\n", macVolumeSettings{Volume: 81, Muted: false}, false},
		{"0,true", macVolumeSettings{Volume: 0, Muted: true}, false},
		{"100,False", macVolumeSettings{Volume: 100, Muted: false}, false},
		{"missing value,false", macVolumeSettings{}, true},
		{"101,false", macVolumeSettings{}, true},
		{"81", macVolumeSettings{}, true},
		{"81,maybe", macVolumeSettings{}, true},
	}
	for _, c := range cases {
		got, err := parseMacVolumeSettings(c.in)
		if (err != nil) != c.wantErr {
			t.Errorf("parseMacVolumeSettings(%q) error = %v, wantErr %v", c.in, err, c.wantErr)
			continue
		}
		if !c.wantErr && got != c.want {
			t.Errorf("parseMacVolumeSettings(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestMacVolumeSetArgs(t *testing.T) {
	got := macVolumeSetArgs(20, false)
	want := []string{"-e", "set volume output volume 20", "-e", "set volume output muted false"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("macVolumeSetArgs = %q, want %q", got, want)
	}
	got = macVolumeSetArgs(81, true)
	want = []string{"-e", "set volume output volume 81", "-e", "set volume output muted true"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("macVolumeSetArgs muted = %q, want %q", got, want)
	}
}

func TestMacDuckSettingsUsesDeviceCurve(t *testing.T) {
	echo := linearCurve(-40)       // Bluetooth output: 70% is -12 dB
	speakers := linearCurve(-63.5) // built-in speakers: 70% is -19 dB
	cases := []struct {
		name       string
		saved      macVolumeSettings
		curve      macVolumeCurve
		wantVolume int
		wantGain   float64
	}{
		{"bluetooth 100", macVolumeSettings{Volume: 100}, echo, 85, gainForDB(macDuckDB)},
		{"bluetooth 81", macVolumeSettings{Volume: 81}, echo, 66, gainForDB(macDuckDB)},
		{"speakers 100", macVolumeSettings{Volume: 100}, speakers, 91, gainForDB(0.09 * 63.5)},
		{"muted 60", macVolumeSettings{Volume: 60, Muted: true}, echo, 45, gainForDB(macDuckDB)},
		{"too low", macVolumeSettings{Volume: 1}, echo, 1, 1},
		{"zero", macVolumeSettings{Volume: 0}, echo, 0, 1},
		{"no curve fallback", macVolumeSettings{Volume: 100}, macVolumeCurve{}, 85, gainForDB(15 * macFallbackDBPerPoint)},
	}
	for _, c := range cases {
		got, gain := macDuckSettings(c.saved, c.curve)
		if got.Volume != c.wantVolume || got.Muted {
			t.Errorf("%s: volume = %+v, want volume %d unmuted", c.name, got, c.wantVolume)
		}
		if math.Abs(gain-c.wantGain) > 1e-6 {
			t.Errorf("%s: gain = %.4f, want %.4f", c.name, gain, c.wantGain)
		}
	}
}

func TestMacDuckSettingsFallsBackWhenCurveFails(t *testing.T) {
	broken := macVolumeCurve{
		scalarToDB: func(float32) (float32, bool) { return 0, false },
		dbToScalar: func(float32) (float32, bool) { return 0, false },
	}
	got, gain := macDuckSettings(macVolumeSettings{Volume: 100}, broken)
	if got.Volume != 85 {
		t.Errorf("volume = %d, want 85", got.Volume)
	}
	if want := gainForDB(15 * macFallbackDBPerPoint); math.Abs(gain-want) > 1e-6 {
		t.Errorf("gain = %.4f, want %.4f", gain, want)
	}
}

func TestMacVolumeFallbackLowersAndRestores(t *testing.T) {
	var calls [][]string
	curve := linearCurve(-40)
	f := &macVolumeFallback{curve: &curve, run: func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if len(calls) == 1 {
			return []byte("81,false\n"), nil
		}
		return nil, nil
	}}
	f.start()
	if !f.active {
		t.Fatal("fallback should be active")
	}
	if wantGain := gainForDB(macDuckDB); math.Abs(f.gain-wantGain) > 1e-6 {
		t.Errorf("gain = %.4f, want %.4f", f.gain, wantGain)
	}
	f.restore()
	if f.active {
		t.Fatal("fallback should be inactive after restore")
	}
	if len(calls) != 3 {
		t.Fatalf("got %d osascript calls, want 3: %v", len(calls), calls)
	}
	if want := append([]string{osascriptPath}, macVolumeSetArgs(66, false)...); !reflect.DeepEqual(calls[1], want) {
		t.Errorf("duck call = %q, want %q", calls[1], want)
	}
	if want := append([]string{osascriptPath}, macVolumeSetArgs(81, false)...); !reflect.DeepEqual(calls[2], want) {
		t.Errorf("restore call = %q, want %q", calls[2], want)
	}
}

func TestMacVolumeFallbackRestoresMutedState(t *testing.T) {
	var calls [][]string
	curve := linearCurve(-40)
	f := &macVolumeFallback{curve: &curve, run: func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if len(calls) == 1 {
			return []byte("60,true\n"), nil
		}
		return nil, nil
	}}
	f.start()
	if want := append([]string{osascriptPath}, macVolumeSetArgs(45, false)...); !reflect.DeepEqual(calls[1], want) {
		t.Errorf("duck call = %q, want %q", calls[1], want)
	}
	f.restore()
	if want := append([]string{osascriptPath}, macVolumeSetArgs(60, true)...); !reflect.DeepEqual(calls[2], want) {
		t.Errorf("restore call = %q, want %q", calls[2], want)
	}
}

func TestMacVolumeFallbackLowVolume(t *testing.T) {
	var calls [][]string
	curve := linearCurve(-40)
	f := &macVolumeFallback{curve: &curve, run: func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if len(calls) == 1 {
			return []byte("10,false\n"), nil
		}
		return nil, nil
	}}
	f.start()
	if want := append([]string{osascriptPath}, macVolumeSetArgs(9, false)...); !reflect.DeepEqual(calls[1], want) {
		t.Errorf("duck call = %q, want %q", calls[1], want)
	}
	f.restore()
	if want := append([]string{osascriptPath}, macVolumeSetArgs(10, false)...); !reflect.DeepEqual(calls[2], want) {
		t.Errorf("restore call = %q, want %q", calls[2], want)
	}
}

func TestMacVolumeFallbackRestoresEvenIfVolumeChangedDuringAlert(t *testing.T) {
	var calls [][]string
	curve := linearCurve(-40)
	f := &macVolumeFallback{curve: &curve, run: func(name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if len(calls) == 1 {
			return []byte("81,false\n"), nil
		}
		return nil, nil
	}}
	f.start()
	f.restore()
	if len(calls) != 3 {
		t.Fatalf("got %d calls, want 3 (get, duck, restore): %v", len(calls), calls)
	}
	if want := append([]string{osascriptPath}, macVolumeSetArgs(81, false)...); !reflect.DeepEqual(calls[2], want) {
		t.Errorf("restore call = %q, want %q", calls[2], want)
	}
}

func TestMacVolumeFallbackSkipsOnError(t *testing.T) {
	f := &macVolumeFallback{run: func(name string, args ...string) ([]byte, error) {
		return []byte("missing value,false"), errors.New("boom")
	}}
	f.start()
	if f.active {
		t.Fatal("fallback should stay inactive when reading volume fails")
	}
	f.restore() // must be a no-op
}

func TestPlatformDuckerPlaybackGain(t *testing.T) {
	d := &platformDucker{fallback: macVolumeFallback{active: true, gain: 9.44}}
	if got := d.PlaybackGain(); got != 9.44 {
		t.Errorf("PlaybackGain = %v, want 9.44", got)
	}
	d.fallback.active = false
	if got := d.PlaybackGain(); got != 1 {
		t.Errorf("inactive PlaybackGain = %v, want 1", got)
	}
}

func TestMacVolumeFallbackSerializesConcurrentRestore(t *testing.T) {
	var mu sync.Mutex
	var calls [][]string
	curve := linearCurve(-40)
	f := &macVolumeFallback{curve: &curve, run: func(name string, args ...string) ([]byte, error) {
		mu.Lock()
		calls = append(calls, append([]string{name}, args...))
		n := len(calls)
		mu.Unlock()
		if n == 1 {
			return []byte("81,false\n"), nil
		}
		return nil, nil
	}}
	f.start()
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); f.restore() }()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 3 {
		t.Fatalf("got %d osascript calls, want 3: %v", len(calls), calls)
	}
}
