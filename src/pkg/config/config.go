package config

import (
	"encoding/json"
	"fmt"
	"focus-helper/src/pkg/models"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const (
	SERVER_PORT        = "8088"
	TEMP_AUDIO_DIR     = "temp_audio"
	ASSETS_DIR         = "assets"
	PROFILES_FILE_NAME = "profiles.json"
)

var currentConfig *models.Config

var envVarRegex = regexp.MustCompile(`\$\{([^:}]+)(?::([^}]*))?\}`)
var envVarInQuotesRegex = regexp.MustCompile(`"\$\{([^:}]+)(?::([^}]*))?\}"`)

func isNumeric(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

func processEnvVars(content string) string {
	// First, handle environment variables inside quotes (for boolean and numeric values)
	result := envVarInQuotesRegex.ReplaceAllStringFunc(content, func(match string) string {
		matches := envVarInQuotesRegex.FindStringSubmatch(match)
		if len(matches) < 2 {
			return match
		}

		envVar := matches[1]
		defaultValue := ""
		if len(matches) > 2 {
			defaultValue = matches[2]
		}

		value := os.Getenv(envVar)
		if value == "" {
			value = defaultValue
		}

		if value == "true" || value == "false" {
			return value // Return without quotes for boolean values
		}
		// Check if value is a number (for integer fields)
		if isNumeric(value) {
			return value // Return without quotes for numeric values
		}
		if value == "" {
			return `""`
		}
		return `"` + value + `"` // Return with quotes for string values
	})

	// Then handle remaining environment variables (not inside quotes)
	result = envVarRegex.ReplaceAllStringFunc(result, func(match string) string {
		matches := envVarRegex.FindStringSubmatch(match)
		if len(matches) < 2 {
			return match
		}

		envVar := matches[1]
		defaultValue := ""
		if len(matches) > 2 {
			defaultValue = matches[2]
		}

		value := os.Getenv(envVar)
		if value == "" {
			value = defaultValue
		}

		if value == "true" || value == "false" {
			return value
		}
		if value == "" {
			return `""`
		}
		return value
	})

	return result
}

func LoadProfiles(filename string) ([]models.Config, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, fmt.Errorf("error to open profile: %w", err)
	}
	defer file.Close()

	content, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("error reading profile file: %w", err)
	}

	processedContent := processEnvVars(string(content))

	var profiles []models.Config
	if err := json.Unmarshal([]byte(processedContent), &profiles); err != nil {
		return nil, fmt.Errorf("error to decode profiles: %w", err)
	}
	return profiles, nil
}

func GetProfileByName(profiles []models.Config, name string) (*models.Config, error) {
	for _, p := range profiles {
		if p.ProfileName == name {
			return &p, nil
		}
	}
	return nil, fmt.Errorf("profile '%s' not found", name)
}

func SaveProfiles(configs []models.Config) error {
	data, err := json.MarshalIndent(configs, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(GetUserConfigPath(), PROFILES_FILE_NAME), data, 0644)
}

func DefaultProfile() models.Config {
	return models.Config{
		ProfileName:       "atc_tower",
		TimeLocation:      "America/Sao_Paulo",
		PersonaName:       "atc_tower",
		Username:          "Pilot Alpha One",
		IdleTimeout:       models.Duration{Duration: 3 * time.Minute},
		ActivityCheckRate: models.Duration{Duration: 30 * time.Second},
		ReduceOSSounds:    true,
		DatabaseFile:      "./focus_helper.db",
		LogFile:           "./focus_helper.log",
		SessionTimeout:    models.Duration{Duration: 1 * time.Hour},
		MCPServerEnabled:  true,
		MCPServerPort:     8089,
		AlertLevels: []models.AlertLevel{
			{
				Enabled:   true,
				Level:     "advisory",
				Threshold: models.Duration{Duration: 45 * time.Minute},
				Actions: []models.ActionConfig{
					{Type: models.ActionSound, SoundFile: "alert_level_1.mp3"},
					{Type: models.ActionSpeak, Text: "Pilot Alpha One, this is Tower. Just a reminder to check your systems and take a short break if needed."},
				},
			},
			{
				Enabled:   true,
				Level:     "caution",
				Threshold: models.Duration{Duration: 90 * time.Minute},
				Actions: []models.ActionConfig{
					{Type: models.ActionSound, SoundFile: "autopilot.mp3"},
					{Type: models.ActionSpeak, Text: "Pilot Alpha One, you have been in a long focus period. We recommend a break to hydrate and stretch."},
				},
			},
			{
				Enabled:   true,
				Level:     "warning",
				Threshold: models.Duration{Duration: 2*time.Hour + 30*time.Minute},
				Actions: []models.ActionConfig{
					{Type: models.ActionSound, SoundFile: "alert_level_3.mp3"},
					{Type: models.ActionPopup, PopupTitle: "Intense focus alert", PopupMessage: "You have been working continuously for a long time. Consider taking a longer break."},
					{Type: models.ActionSpeak, Text: "Pilot Alpha One, we detect signs of high hyperfocus. Take a break now to keep your performance and well-being."},
				},
			},
			{
				Enabled:   true,
				Level:     "time_critical",
				Threshold: models.Duration{Duration: 4 * time.Hour},
				Actions: []models.ActionConfig{
					{Type: models.ActionSpeak, Text: "Mayday, mayday. Pilot Alpha One, burnout risk detected. Disengage autopilot and take a mandatory break immediately."},
				},
			},
		},
	}
}

// GetUserConfigPath is ~/.config/focushelper, or FOCUSHELPER_CONFIG_PATH if set.
func GetUserConfigPath() string {
	userConfigPath := os.Getenv("FOCUSHELPER_CONFIG_PATH")
	if userConfigPath == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			log.Fatalf("Error getting user config directory: %v", err)
		}
		userConfigPath = filepath.Join(configDir, "focushelper")
	}
	err := os.MkdirAll(userConfigPath, 0755)
	if err != nil {
		log.Fatalf("Error creating user config directory: %v", err)
	}
	return userConfigPath
}

func GetAssetPath(filename string) string {
	return filepath.Join(GetUserConfigPath(), "assets", filename)
}

func LoadConfig(profileName string, debug bool) (*models.Config, error) {
	profilePath := filepath.Join(GetUserConfigPath(), PROFILES_FILE_NAME)

	profiles, err := LoadProfiles(profilePath)
	if err != nil {
		return nil, fmt.Errorf("error loading profiles: %w", err)
	}

	cfg, err := GetProfileByName(profiles, profileName)
	if err != nil {
		return nil, fmt.Errorf("profile '%s' not found: %w", profileName, err)
	}
	if cfg.PersonaName == "" {
		cfg.PersonaName = "atc_tower"
	}

	if debug {
		cfg.DEBUG = true
		log.Println("DEBUG mode enabled: Overriding time settings for faster testing.")

		logDir := filepath.Dir(cfg.LogFile)
		cfg.DatabaseFile = filepath.Join(logDir, "focus_helper_debug.db")
		cfg.LogFile = filepath.Join(logDir, "focus_helper_debug.log")

		log.Printf("Debug log: %s DB file: %s", cfg.LogFile, cfg.DatabaseFile)

		for i := range cfg.AlertLevels {
			newThreshold := time.Duration((i+1)*15) * time.Second
			cfg.AlertLevels[i].Threshold = models.Duration{Duration: newThreshold}
			log.Printf("DEBUG: Alert level '%s' threshold set to %s", cfg.AlertLevels[i].Level, cfg.AlertLevels[i].Threshold.Duration)
		}
	}
	currentConfig = cfg
	return cfg, nil
}

func GetConfig() *models.Config {
	return currentConfig
}
