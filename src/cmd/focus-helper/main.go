package main

import (
	"context"
	"errors"
	"io"

	"flag"
	"fmt"
	"focus-helper/src/pkg/actions"
	"focus-helper/src/pkg/activity"
	"focus-helper/src/pkg/audio"
	"focus-helper/src/pkg/config"
	"focus-helper/src/pkg/database"
	logging "focus-helper/src/pkg/loggin"
	"focus-helper/src/pkg/mcp"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/panel"
	"focus-helper/src/pkg/plugins"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
	"focus-helper/src/pkg/utils"
	"focus-helper/src/pkg/variables"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type appComponents struct {
	activityMonitor *activity.Activity
	appState        *state.AppState
	mcpServer       *mcp.MCPServer
}

// instanceLock stays referenced so it is never garbage collected and closed.
var instanceLock io.Closer

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	defer utils.ClearTempAudioOnExit()
	defer audio.RestoreDucking()

	appConfig, err := loadConfiguration()
	if err != nil {
		log.Fatalf("Error loading configuration: %v", err)
	}

	logging.SetupLogger(appConfig)
	log.Println("--- Starting focus helper ---")

	if appConfig.DEBUG {
		log.Println("!!!!!!!!!! RUNNING IN DEBUG MODE !!!!!!!!!!")
	}

	components, err := initComponents(ctx, &wg, appConfig)
	if err != nil {
		log.Fatalf("Error initializing components: %v", err)
	}
	defer components.appState.DB.Close()

	sessionTimeout := components.appState.AppConfig.SessionTimeout.Duration
	if sessionTimeout == 0 {
		sessionTimeout = 1 * time.Hour
		log.Println("Session timeout not configured, using default: 1 hour")
	} else {
		log.Printf("Session timeout configured: %v", sessionTimeout)
	}

	if err := database.CleanupOldSessions(components.appState.DB, sessionTimeout); err != nil {
		log.Printf("Warning: Failed to cleanup old sessions: %v", err)
	}

	currentSession, err := database.GetCurrentSessionWithTimeout(components.appState.DB, sessionTimeout)
	if err != nil {
		log.Fatalf("Error checking for active session: %v", err)
	}

	if currentSession != nil {
		components.appState.CurrentSessionID = currentSession.ID
		components.appState.ResumeUsage(currentSession.StartTime, time.Now())
		log.Printf("Resumed existing session (ID: %s) started at: %s",
			currentSession.ID, currentSession.StartTime.Format("2006-01-02 15:04:05"))
	} else {
		components.appState.StartUsage(time.Now())
		components.appState.LastActivityTime = time.Now()
		components.appState.LastHumanActivityTime = time.Now()
		log.Println("Starting fresh - no recent session to resume")
	}

	actions.Init(components.appState)
	setupCustomVariables(components.appState)
	startServices(ctx, &wg, components)

	<-sigChan
	log.Println("Interrupt signal received, initiating shutdown...")

	if components.appState.CurrentSessionID != "" {
		log.Println("Closing current session...")
		if err := database.EndSession(components.appState.DB, components.appState.CurrentSessionID); err != nil {
			log.Printf("Error closing session: %v", err)
		}
	}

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
	db, err := database.Init(appConfig.DatabaseFile)
	if err != nil {
		return nil, err
	}

	appStateDependencies := state.AppStateDependencies{
		VarProcessor: variables.NewProcessor(),
		DB:           db,
		AppConfig:    appConfig,
	}

	appState := state.NewAppState(appStateDependencies)
	wg.Add(1)
	go appState.EventLoop(ctx, wg)
	fmt.Println("Event loop started in the background.")
	activityMonitor := activity.NewActivity(appState)

	var mcpServer *mcp.MCPServer
	if appConfig.MCPServerEnabled {
		mcpServer = mcp.NewMCPServer(appState, appState.DB)
		log.Printf("MCP server initialized on port %d", appConfig.MCPServerPort)
	}

	return &appComponents{
		activityMonitor: activityMonitor,
		appState:        appState,
		mcpServer:       mcpServer,
	}, nil
}

func startServices(ctx context.Context, wg *sync.WaitGroup, c *appComponents) {
	defer wg.Done()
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
		if err := c.mcpServer.Start(c.appState.AppConfig.MCPServerPort); err != nil {
			log.Printf("MCP server error: %v", err)
		}
	}()
	log.Printf("MCP server started on port %d", c.appState.AppConfig.MCPServerPort)

	go actions.ExecuteSequence(actions.StartupSequence(speech.Text))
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
