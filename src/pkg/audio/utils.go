package audio

import (
	"fmt"
	"log"
	"os/exec"
	"runtime"
)

func playCommand(goos, filename string, volume float64) ([]string, error) {
	v := fmt.Sprintf("%.2f", volume)
	switch goos {
	case "linux", "windows":
		return []string{"play", "-q", filename, "vol", v}, nil
	case "darwin":
		return []string{"afplay", "-v", v, filename}, nil
	default:
		return nil, fmt.Errorf("unsupported OS: %s", goos)
	}
}

func playFile(filename string, volume float64, stopChan chan any) error {
	args, err := playCommand(runtime.GOOS, filename, volume)
	if err != nil {
		return err
	}
	cmd := exec.Command(args[0], args[1:]...)

	if err := cmd.Start(); err != nil {
		return err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case <-stopChan:
		log.Println("Playback stopped by external signal.")
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return nil
	case err := <-done:
		if err != nil {
			return fmt.Errorf("playback command failed: %w", err)
		}
		return nil
	}
}
