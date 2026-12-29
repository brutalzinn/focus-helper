package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"flag"
	"focus-helper/src/pkg/actions"
	"focus-helper/src/pkg/activity"
	"focus-helper/src/pkg/audio"
	"focus-helper/src/pkg/capacity"
	"focus-helper/src/pkg/config"
	"focus-helper/src/pkg/focustime"
	logging "focus-helper/src/pkg/loggin"
	"focus-helper/src/pkg/mcp"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/panel"
	"focus-helper/src/pkg/plugins"
	"focus-helper/src/pkg/rchat/plugin"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
	"focus-helper/src/pkg/utils"
	"focus-helper/src/pkg/variables"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type appComponents struct {
	activityMonitor *activity.Activity
	appState        *state.AppState
	mcpServer       *mcp.MCPServer
	capacitySvc     *capacity.Service
}

// instanceLock stays referenced so it is never garbage collected and closed.
var instanceLock io.Closer

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, shutdownSignals()...)
	defer utils.ClearTempAudioOnExit()
	defer audio.RestoreDucking()

	appConfig, err := loadConfiguration()
	if err != nil {
		log.Fatalf("Error loading configuration: %v", err)
	}

	// OpenTogg is optional. The built-in plain-text tracker always works, so
	// startup never depends on OpenTogg (or any other plugin) being configured.
	logging.SetupLogger(appConfig)
	log.Println("--- Starting focus helper ---")

	if appConfig.DEBUG {
		log.Println("!!!!!!!!!! RUNNING IN DEBUG MODE !!!!!!!!!!")
	}

	components, err := initComponents(ctx, &wg, appConfig)
	if err != nil {
		log.Fatalf("Error initializing components: %v", err)
	}

	actions.Init(components.appState)
	setupCustomVariables(components.appState)
	restoreFocusUsage(ctx, components.appState)
	clearLocation := time.Local
	if appConfig.TimeLocation != "" {
		if loc, err := time.LoadLocation(appConfig.TimeLocation); err == nil {
			clearLocation = loc
		}
	}
	logging.RunDailyLogClear(ctx, &wg, clearLocation, logging.LogFiles(appConfig.LogFile))
	startServices(ctx, &wg, components)

	<-sigChan
	log.Println("Interrupt signal received, initiating shutdown...")
	// Stop speech/sounds and restore any ducked system volume before plugins
	// and services wind down.
	actions.StopCurrentActions()
	audio.RestoreDucking()

	cancel()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		log.Println("All services stopped gracefully. Exiting.")
	case <-time.After(10 * time.Second):
		log.Println("Shutdown timeout reached, forcing exit.")
	}
	// Final generic sweep of any plugin process groups still recorded.
	plugins.ReapLeftoverGroups(plugins.StopTimeout)
}

func loadConfiguration() (*models.Config, error) {
	debugFlag := flag.Bool("debug", false, "Enable debug mode for faster testing.")
	profileFlag := flag.String("profile", "default", "Profile name to load from profiles.json.")
	mcpServerFlag := flag.Bool("mcp", false, "Enable MCP server")
	mcpPortFlag := flag.Int("mcp-port", 8089, "MCP server port")
	flag.Parse()

	if profileFlag == nil || *profileFlag == "" {
		return nil, errors.New("profile flag cannot be empty")
	}

	cfg, err := config.LoadConfig(*profileFlag, *debugFlag)
	if err != nil {
		return nil, err
	}

	// one instance only: two would speak over each other. Held until exit.
	if instanceLock, err = utils.SingleInstance(utils.InstanceAddr); err != nil {
		return nil, err
	}

	if *mcpServerFlag {
		cfg.MCPServerEnabled = true
		cfg.MCPServerPort = *mcpPortFlag
	}

	return cfg, nil
}

func initComponents(ctx context.Context, wg *sync.WaitGroup, appConfig *models.Config) (*appComponents, error) {
	appStateDependencies := state.AppStateDependencies{
		VarProcessor: variables.NewProcessor(),
		AppConfig:    appConfig,
	}

	appState := state.NewAppState(appStateDependencies)
	wg.Add(1)
	go appState.EventLoop(ctx, wg)
	activityMonitor := activity.NewActivity(appState)

	capacitySvc := newCapacityService(appConfig, appState)
	activityMonitor.SetCapacityService(capacitySvc, appConfig.CapacityCooldownQuiet())
	actions.SetCrisisModeFn(func() bool {
		return capacitySvc.GetStatus().Mode.Mode == capacity.ModeCrisis
	})
	actions.SetCapacityStatusLineFn(func() string {
		status := capacitySvc.GetStatus()
		return fmt.Sprintf(
			"capacity_mode=%s (reason=%q) cooldown_acked=%v distinct_contexts=%d fatigue_multiplier=%.2f",
			status.Mode.Mode, status.Mode.Reason, status.Cooldown.Acked,
			status.Window.DistinctContexts, status.Window.FatigueMultiplier,
		)
	})

	// The RChat agent plugin is optional: without its env vars nothing starts.
	if cfg, ok := plugin.FromEnv(); ok {
		conn, err := plugin.LoadConnection(cfg.StorePath)
		if err != nil {
			log.Printf("[RChat] cannot read %s: %v", cfg.StorePath, err)
		}
		rp := plugin.New(cfg, conn)
		rp.OnConfirmed = func(c plugin.Confirmation) {
			capacitySvc.AckCooldown("rchat", "wakeup.confirmed "+c.ID+" by "+c.UserName)
		}
		actions.SetRChatPlugin(rp)
		go func() {
			if err := rp.Serve(ctx, plugin.Addr()); err != nil {
				log.Printf("[RChat] plugin server: %v", err)
			}
		}()
		if conn == nil {
			log.Printf("[RChat] plugin not connected; open %s", rp.ConnectURL())
		}
	}

	var mcpServer *mcp.MCPServer
	if appConfig.MCPServerEnabled {
		mcpServer = mcp.NewMCPServer(appState)
		mcpServer.SetCapacityService(capacitySvc)
		log.Printf("MCP server initialized on port %d", appConfig.MCPServerPort)
	}

	return &appComponents{
		activityMonitor: activityMonitor,
		appState:        appState,
		mcpServer:       mcpServer,
		capacitySvc:     capacitySvc,
	}, nil
}

// newCapacityService builds the shared capacity.Service, persisting mode
// state at <config dir>/runtime-state.json (or CapacityConfig.RuntimeStateFile).
func newCapacityService(appConfig *models.Config, appState *state.AppState) *capacity.Service {
	statePath := appConfig.Capacity.RuntimeStateFile
	if statePath == "" {
		statePath = filepath.Join(config.GetUserConfigPath(), "runtime-state.json")
	}
	store := capacity.NewStore(statePath)
	notifier := capacity.NewNotifier(appConfig.Capacity.CrisisWebhookURL)
	app := &capacity.AppState{ResetAlertStateFn: appState.ResetAlertState}
	return capacity.NewService(app, store, notifier, appConfig.CapacityContextWindow())
}

func startServices(ctx context.Context, wg *sync.WaitGroup, c *appComponents) {
	plugins.Start(ctx, wg, c.appState.AppConfig.Plugins)
	wg.Add(1)
	go c.activityMonitor.ActivityLoop(ctx, wg)

	wg.Add(1)
	go func() {
		defer wg.Done()
		addr := panel.Addr()
		log.Printf("Web panel starting on http://localhost:%s", strings.TrimPrefix(addr, "127.0.0.1:"))
		if err := panel.Start(ctx, addr, c.appState); err != nil {
			log.Printf("Panel server error: %v", err)
		}
	}()

	if c.mcpServer == nil {
		return
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := c.mcpServer.Start(ctx, c.appState.AppConfig.MCPServerPort); err != nil {
			log.Printf("MCP server error: %v", err)
		}
	}()
	log.Printf("MCP server started on port %d", c.appState.AppConfig.MCPServerPort)

	go actions.ExecuteSequence(actions.StartupSequence(speech.Text))
}

// restoreFocusUsage rebuilds the continuous focus clock from OpenTogg (when
// configured and reachable) or the built-in plain-text focus-time file, so a
// daemon restart does not drop accumulated focus time and never fails startup.
func restoreFocusUsage(ctx context.Context, appState *state.AppState) {
	now := time.Now()
	idleTimeout := time.Duration(0)
	configured := ""
	if appState != nil && appState.AppConfig != nil {
		idleTimeout = appState.AppConfig.IdleTimeout.Duration
		configured = appState.AppConfig.FocusTimeFile
		if configured == "" {
			configured = appState.AppConfig.TimeTrackingFile
		}
	}
	path := focustime.PathForConfig(configured)
	var localDuration time.Duration
	if records, err := focustime.ReadRecords(path); err == nil {
		localDuration = focustime.RecentFocusDuration(records, now, idleTimeout)
	} else {
		log.Printf("Local focus-time file unavailable (%s), starting fresh: %v", path, err)
	}

	duration := localDuration
	source := "local focus-time file"
	if client := opentogg.DefaultClient(); client.Enabled() {
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		remote, err := client.CurrentFocusDuration(callCtx, now, idleTimeout)
		cancel()
		if err != nil {
			log.Printf("OpenTogg focus telemetry unavailable, using local focus time: %v", err)
		} else if remote > 0 {
			duration = remote
			source = "OpenTogg"
		}
	}
	if duration > 0 {
		appState.StartUsage(now.Add(-duration))
		log.Printf("Restored focus time from %s: %s", source, duration.Round(time.Second))
	} else {
		appState.StartUsage(now)
		log.Println("Starting fresh - no active focus time")
	}
	appState.LastActivityTime = now
	appState.LastHumanActivityTime = now
}

func setupCustomVariables(appState *state.AppState) {
	vp := appState.VarProcessor
	vp.RegisterHandler("level", func(...string) string {
		if appState.Hyperfocus != nil {
			return speech.LevelLabel(appState.Hyperfocus.Level)
		}
		return speech.LevelLabel("")
	})
	vp.RegisterHandler("activity_duration", func(...string) string {
		return speech.Duration(appState.UsageDurationAt(time.Now()))
	})
	vp.RegisterHandler("username", func(...string) string { return appState.AppConfig.Username })
	vp.RegisterHandler("profile", func(...string) string { return appState.AppConfig.ProfileName })
	vp.RegisterHandler("subject", func(...string) string {
		if subject := appState.Subject(); subject != "" {
			return subject
		}
		return "General Use"
	})
	vp.RegisterHandler("date", func(...string) string { return speech.Date(now(appState)) })
	vp.RegisterHandler("time", func(...string) string { return speech.Clock(now(appState)) })
}

func now(appState *state.AppState) time.Time {
	loc, err := time.LoadLocation(appState.AppConfig.TimeLocation)
	if err != nil {
		return time.Now()
	}
	return time.Now().In(loc)
}
