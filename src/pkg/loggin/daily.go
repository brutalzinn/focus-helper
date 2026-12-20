package loggin

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	dailyClearHour   = 23
	dailyClearMinute = 59
)

// NextDailyClear returns the next 23:59 in loc strictly after now.
func NextDailyClear(now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	now = now.In(loc)
	target := time.Date(now.Year(), now.Month(), now.Day(), dailyClearHour, dailyClearMinute, 0, 0, loc)
	if !target.After(now) {
		target = target.AddDate(0, 0, 1)
	}
	return target
}

// LogFiles returns focus-helper's log files that are cleared daily.
func LogFiles(logFile string) []string {
	if logFile == "" {
		logFile = "focus_helper.log"
	}
	seen := make(map[string]bool)
	var out []string
	add := func(path string) {
		if path == "" {
			return
		}
		clean := filepath.Clean(path)
		if !seen[clean] {
			seen[clean] = true
			out = append(out, clean)
		}
	}
	add(logFile)
	add(filepath.Join(filepath.Dir(logFile), "stdout.log"))
	add(HookLogPath())
	return out
}

// ClearLogFiles truncates existing log files to zero bytes.
func ClearLogFiles(paths []string) error {
	var firstErr error
	for _, path := range paths {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			if !os.IsNotExist(err) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if info.IsDir() || info.Size() == 0 {
			continue
		}
		if err := os.Truncate(path, 0); err != nil {
			log.Printf("log clear: %s: %v", path, err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// RunDailyLogClear clears paths every day at 23:59 in loc until ctx is done.
func RunDailyLogClear(ctx context.Context, wg *sync.WaitGroup, loc *time.Location, paths []string) {
	if loc == nil {
		loc = time.Local
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			timer := time.NewTimer(time.Until(NextDailyClear(time.Now(), loc)))
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					<-timer.C
				}
				return
			case <-timer.C:
				_ = ClearLogFiles(paths)
			}
		}
	}()
}
