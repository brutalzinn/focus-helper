package audio

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

func playCommand(goos, filename string, volume float64) ([]string, error) {
	v := fmt.Sprintf("%.2f", volume)
	switch goos {
	case "linux":
		return []string{"play", "-q", filename, "vol", v}, nil
	case "windows":
		pct := int(volume*100 + 0.5)
		if pct > 100 {
			pct = 100
		}
		return []string{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", "-volume", fmt.Sprint(pct), filename}, nil
	case "darwin":
		return []string{"/usr/bin/afplay", "-v", v, filename}, nil
	default:
		return nil, fmt.Errorf("unsupported OS: %s", goos)
	}
}

// boostFilter is the ffmpeg filter used on macOS to raise focus-helper's clip
// above the ducked system volume while the limiter prevents hard clipping.
func boostFilter(volume, gain float64) string {
	return fmt.Sprintf("volume=%.3f,alimiter=limit=0.98", volume*gain)
}

// boostRenderCommand renders the boosted clip to a PCM WAV file with ffmpeg.
// Rendering to a file and playing it with /usr/bin/afplay is more reliable
// under launchd than ffplay/SDL and avoids afplay's non-linear -v behavior
// when boosting above 1.
func boostRenderCommand(filename, outPath string, volume, gain float64) []string {
	return []string{"ffmpeg", "-y", "-loglevel", "error", "-i", filename, "-af", boostFilter(volume, gain), "-c:a", "pcm_s16le", outPath}
}

func playCommandWithGain(goos, filename, boostedPath string, volume, gain float64) ([]string, error) {
	if goos == "darwin" && gain > 1.001 {
		return []string{"/usr/bin/afplay", "-v", "1.00", boostedPath}, nil
	}
	return playCommand(goos, filename, volume)
}

// preparePlayback returns the player command and a cleanup function. On macOS
// when the system volume is ducked, the clip is rendered with the compensating
// gain; if that fails (for example ffmpeg is missing), it falls back to playing
// the original clip without boost.
func preparePlayback(filename string, volume float64, ducker audioDucker) ([]string, func(), error) {
	gain := 1.0
	if ducker != nil {
		if g := ducker.PlaybackGain(); g > 1 {
			gain = g
		}
	}
	cleanup := func() {}
	if runtime.GOOS == "darwin" && gain > 1.001 {
		tmp, err := os.CreateTemp("", "focushelper-boost-*.wav")
		if err != nil {
			log.Printf("audio duck: creating temporary clip: %v", err)
		} else {
			outPath := tmp.Name()
			_ = tmp.Close()
			renderArgs := boostRenderCommand(filename, outPath, volume, gain)
			out, renderErr := exec.Command(renderArgs[0], renderArgs[1:]...).CombinedOutput()
			if renderErr == nil {
				args, err := playCommandWithGain(runtime.GOOS, filename, outPath, volume, gain)
				if err != nil {
					_ = os.Remove(outPath)
					return nil, cleanup, err
				}
				return args, func() { _ = os.Remove(outPath) }, nil
			}
			_ = os.Remove(outPath)
			log.Printf("audio duck: boosting clip with ffmpeg failed: %v: %s", renderErr, strings.TrimSpace(string(out)))
		}
	}
	args, err := playCommand(runtime.GOOS, filename, volume)
	return args, cleanup, err
}

func playFile(filename string, volume float64, stopChan chan any, ducker audioDucker) error {
	args, cleanup, err := preparePlayback(filename, volume, ducker)
	if err != nil {
		return err
	}
	defer cleanup()
	cmd := exec.Command(args[0], args[1:]...)

	if err := cmd.Start(); err != nil {
		return err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	if ducker != nil && cmd.Process != nil {
		ducker.PlaybackStarted(cmd.Process.Pid)
	}

	select {
	case <-stopChan:
		log.Println("Playback stopped by external signal.")
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
		return nil
	case err := <-done:
		if err != nil {
			return fmt.Errorf("playback command failed: %w", err)
		}
		return nil
	}
}
