package activity

import (
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/go-vgo/robotgo"
)

type RobotInterface interface {
	Location() (int, int)
	GetTitle() string
}

type RobotWrapper struct{}

func (r RobotWrapper) Location() (int, int) {
	return robotgo.Location()
}

func (r RobotWrapper) GetTitle() string {
	return robotgo.GetTitle()
}

var (
	robot     RobotInterface = RobotWrapper{}
	titleFunc                = platformTitle
)

// platformTitle reads the active app through LaunchServices on macOS instead
// of robotgo's Accessibility API. That keeps focus-helper free of the macOS
// "control this Mac" / Accessibility prompt. Other platforms keep robotgo.
func platformTitle() string {
	if runtime.GOOS == "darwin" {
		return frontAppName()
	}
	return robot.GetTitle()
}

// frontAppName returns the frontmost application's name, e.g. "Safari".
// /usr/bin/lsappinfo is a direct exec: no Apple Events, no Accessibility.
func frontAppName() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "/usr/bin/lsappinfo", "front").Output()
	if err != nil {
		return ""
	}
	asn := strings.TrimSpace(string(out))
	if !strings.HasPrefix(asn, "ASN:") {
		return ""
	}

	out, err = exec.CommandContext(ctx, "/usr/bin/lsappinfo", "info", asn).Output()
	if err != nil {
		return ""
	}
	return parseAppInfo(string(out))
}

// parseAppInfo reads the app name out of `lsappinfo info` output. The bundle
// path is preferred because it keeps the full app name ("Visual Studio Code"
// instead of "Code"), which is what hyperfocus_associations key on.
func parseAppInfo(info string) string {
	if p := quotedValue(info, `bundle path="`); p != "" {
		return strings.TrimSuffix(filepath.Base(p), ".app")
	}
	line, _, _ := strings.Cut(info, "\n")
	return quotedValue(line, `"`)
}

// quotedValue returns the text after marker up to the next double quote.
func quotedValue(s, marker string) string {
	i := strings.Index(s, marker)
	if i < 0 {
		return ""
	}
	rest := s[i+len(marker):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func safeGetTitle() string {
	title := ""
	defer func() {
		if r := recover(); r != nil {
			log.Printf("Recovered from title lookup panic: %v", r)
			title = "Unknown"
		}
	}()

	originalStderr := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	title = titleFunc()

	w.Close()
	os.Stderr = originalStderr

	io.Copy(io.Discard, r)

	if title == "" {
		return "Unknown"
	}
	return title
}

func safeGetTitleWithRetry() string {
	maxRetries := 3
	for i := 0; i < maxRetries; i++ {
		title := safeGetTitle()
		if title != "Unknown" {
			return title
		}

		time.Sleep(100 * time.Millisecond)
	}
	return "Unknown"
}
