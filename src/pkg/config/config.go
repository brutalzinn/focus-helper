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
	"strings"
	"time"
)

const (
	SERVER_PORT              = "8088"
	TEMP_AUDIO_DIR           = "temp_audio"
	TTS_CACHE_DIR            = "tts_cache"
	ASSETS_DIR               = "assets"
	PROFILES_FILE_NAME       = "profiles.json"
	DEBUG_PROFILES_FILE_NAME = "profiles.debug.json"
)

var currentConfig *models.Config

var envVarRegex = regexp.MustCompile(`\$\{([^:}]+)(?::([^}]*))?\}`)
var envVarInQuotesRegex = regexp.MustCompile(`"\$\{([^:}]+)(?::([^}]*))?\}"`)

func isNumeric(s string) bool {
	_, err := strconv.ParseFloat(s, 64)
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

	// Then handle remaining environment variables (not a whole quoted value).
	result = replaceUnquotedEnvVars(result)
	return result
}

func replaceUnquotedEnvVars(content string) string {
	matches := envVarRegex.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		return content
	}

	var out strings.Builder
	prev := 0
	for _, match := range matches {
		out.WriteString(content[prev:match[0]])
		envVar := content[match[2]:match[3]]
		defaultValue := ""
		if match[4] >= 0 {
			defaultValue = content[match[4]:match[5]]
		}

		value := os.Getenv(envVar)
		if value == "" {
			value = defaultValue
		}

		// Inside a JSON string an empty value is simply empty. A standalone
		// empty value still needs quotes to keep the document valid.
		if value == "" && !insideJSONString(content, match[0]) {
			value = `""`
		}
		out.WriteString(value)
		prev = match[1]
	}
	out.WriteString(content[prev:])
	return out.String()
}

func insideJSONString(content string, pos int) bool {
	inString := false
	for i := 0; i < pos && i < len(content); i++ {
		switch content[i] {
		case '\\':
			i++
		case '"':
			inString = !inString
		}
	}
	return inString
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
		Username:          "Pilot Alpha One",
		IdleTimeout:       models.Duration{Duration: 3 * time.Minute},
		ActivityCheckRate: models.Duration{Duration: 30 * time.Second},
		LogFile:           "./focus_helper.log",
		FocusTimeFile:     "",
		Speech: models.SpeechConfig{
			Engine: "goboeing",
			Rate:   0.9,
			Volume: 0.7,
		},
		PassiveActivity: models.PassiveActivityConfig{
			SubjectPatterns: models.DefaultPassiveSubjectPatterns(),
			UsageWeight:     float64Ptr(0),
		},
		Capacity: models.CapacityConfig{
			ContextWindow:     &models.Duration{Duration: 15 * time.Minute},
			CooldownQuiet:     &models.Duration{Duration: 10 * time.Minute},
			ReducedModeFactor: float64Ptr(0.5),
		},
		MCPServerEnabled: true,
		MCPServerPort:    8089,
		AlertLevels: []models.AlertLevel{
			{
				Enabled:   true,
				Level:     "advisory",
				Threshold: models.Duration{Duration: 45 * time.Minute},
				Actions: []models.ActionConfig{
					{Type: models.ActionSpeak, Text: "Advisory. Focus time %activity_duration%. Slow down. Drink some water. Look away from the screen. You can take a break at any time."},
					{Type: models.ActionMagiDecision},
				},
			},
			{
				Enabled:   true,
				Level:     "caution",
				Threshold: models.Duration{Duration: 75 * time.Minute},
				Actions: []models.ActionConfig{
					{Type: models.ActionSpeak, Text: "Caution. Focus time %activity_duration%. Choose a stopping point. Check your body: food, water, bathroom. You do not need to finish everything now."},
					{Type: models.ActionMagiDecision},
				},
			},
			{
				Enabled:   true,
				Level:     "warning",
				Tolerance: 7,
				Threshold: models.Duration{Duration: 95 * time.Minute},
				Actions: []models.ActionConfig{
					{Type: models.ActionSpeak, Text: "Warning. Focus time %activity_duration%. Stop at the next safe point. Save your work. Write one next step. Your body needs a break."},
					{Type: models.ActionMagiDecision},
				},
			},
			{
				Enabled:   true,
				Level:     "time_critical",
				Tolerance: 12,
				Threshold: models.Duration{Duration: 2 * time.Hour},
				Actions: []models.ActionConfig{
					{Type: models.ActionSound, Volume: 0.4, SoundFile: "boeing/autopilot_disconnect.mp3"},
					{Type: models.ActionSpeak, Text: "Break time now. Focus time %activity_duration%. Stand up. Drink water. Step away from the screen. It is safe to stop.", Rate: 0.85, Volume: 0.7},
					{Type: models.ActionMagiDecision},
				},
				Repeat: &models.RepeatConfig{
					Interval:      models.Duration{Duration: 5 * time.Minute},
					BackoffFactor: 1.5,
					MaxInterval:   models.Duration{Duration: 15 * time.Minute},
					MaxRepeats:    0,
					Sequences: []models.ActionSequenceConfig{
						{Actions: []models.ActionConfig{{Type: models.ActionSound, Volume: 0.4, SoundFile: "boeing/pull-up.mp3"}, {Type: models.ActionSpeak, Text: "Body check. Unclench your jaw. Drop your shoulders. Look away from the screen for twenty seconds. Take one slow breath.", Rate: 0.85, Volume: 0.7}, {Type: models.ActionMagiDecision}}},
						{Actions: []models.ActionConfig{{Type: models.ActionSound, Volume: 0.4, SoundFile: "boeing/pull-up.mp3"}, {Type: models.ActionSpeak, Text: "Water check. Take three slow sips. Do you need the bathroom?", Rate: 0.85, Volume: 0.7}}},
						{Actions: []models.ActionConfig{{Type: models.ActionSound, Volume: 0.4, SoundFile: "boeing/pull-up.mp3"}, {Type: models.ActionSpeak, Text: "Stand up. Put both feet on the floor. Stretch your arms overhead once. Lower the lights or reduce noise if that helps.", Rate: 0.85, Volume: 0.7}}},
						{Actions: []models.ActionConfig{{Type: models.ActionSound, Volume: 0.4, SoundFile: "boeing/pull-up.mp3"}, {Type: models.ActionSpeak, Text: "Save your work. Write the next tiny step on one line. Then step away for five minutes.", Rate: 0.85, Volume: 0.7}}},
						{Actions: []models.ActionConfig{{Type: models.ActionRChatWakeup, Enabled: boolPtr(false), URL: "https://chatme.rchat.tech", Headers: map[string]string{"Authorization": "Bearer "}, Timeout: models.Duration{Duration: 5 * time.Second}, ChannelID: "", SourceName: "focus-helper", Target: "", Text: "Hiperfocus alert: %username% is still in hyperfocus after %activity_duration% on %subject%. Take a break now.", Metadata: map[string]string{"source": "focus-helper", "event": "hyperfocus", "level": "%level%", "subject": "%subject%"}}}},
						{Actions: []models.ActionConfig{{Type: models.ActionSound, Volume: 0.4, SoundFile: "boeing/pull-up.mp3"}, {Type: models.ActionSpeak, Text: "You have been focused for a long time. It is okay to stop now. Ask for help if you need it.", Rate: 0.8, Volume: 0.65}}},
					},
				},
			},
		},
	}
}

func boolPtr(value bool) *bool          { return &value }
func float64Ptr(value float64) *float64 { return &value }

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
	fileName := PROFILES_FILE_NAME
	if debug {
		fileName = DEBUG_PROFILES_FILE_NAME
	}
	profilePath := filepath.Join(GetUserConfigPath(), fileName)

	profiles, err := LoadProfiles(profilePath)
	if err != nil {
		return nil, fmt.Errorf("error loading profiles: %w", err)
	}

	cfg, err := GetProfileByName(profiles, profileName)
	if err != nil {
		return nil, fmt.Errorf("profile '%s' not found: %w", profileName, err)
	}

	if debug {
		cfg.DEBUG = true
		log.Printf("DEBUG mode: using %s", profilePath)
		logDir := filepath.Dir(cfg.LogFile)
		cfg.LogFile = filepath.Join(logDir, "focus_helper_debug.log")
	}
	currentConfig = cfg
	return cfg, nil
}

func GetConfig() *models.Config {
	return currentConfig
}
