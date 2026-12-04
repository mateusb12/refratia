// Package config reads the process environment once, at startup: the
// optional .env file first, then every variable the server uses.
package config

import (
	"os"
	"runtime/debug"
	"strings"

	"refratia/backend/src/shared/database"
	"refratia/backend/src/shared/fileStorage"
)

type Config struct {
	Port string
	// WriteToken (CASE_DELETE_TOKEN) authorizes deleting cases and writing
	// saved exams; empty disables those routes.
	WriteToken  string
	CORSOrigins []string
	Database    database.Config
	Storage     fileStorage.Config
	OpenAI      OpenAI
	Claude      Claude
	// AppCommit is the deployed commit, recorded on every intake run.
	AppCommit string
}

// OpenAI is the optional gap-filling fallback of the OCR engine; an empty
// APIKey disables it.
type OpenAI struct {
	APIKey string
	Model  string
}

// Claude is the optional Claude Vision engine. Fixture names a recorded answer
// file replayed instead of calling the API.
type Claude struct {
	APIKey  string
	Model   string
	Fixture string
}

// defaultClaudeVisionModel: Sonnet 5.5 matched Opus 5.5 on every verified field
// and verdict of the 2026-11-25 comparison at ~54% of the cost.
// CLAUDE_VISION_MODEL overrides it (e.g. claude-opus-5-5).
const defaultClaudeVisionModel = "claude-sonnet-5-5"

// Load reads .env (unless REFRATIA_NO_DOTENV is set) and then the environment.
func Load() (Config, error) {
	// Isolated test/benchmark runs must never inherit credentials from the
	// developer .env (which may point at production Postgres/Tigris).
	if os.Getenv("REFRATIA_NO_DOTENV") == "" {
		for _, path := range []string{".env", "../.env", "backend/.env"} {
			loadEnvFile(path)
		}
	}
	storage, err := fileStorage.ConfigFromEnv()
	if err != nil {
		return Config{}, err
	}
	config := Config{
		Port:        database.EnvOr("PORT", "3000"),
		WriteToken:  os.Getenv("CASE_DELETE_TOKEN"),
		Database:    database.ConfigFromEnv(),
		Storage:     storage,
		CORSOrigins: strings.Split(database.EnvOr("CORS_ORIGINS", "http://localhost:5173,https://mateusb12.github.io"), ","),
		OpenAI:      OpenAI{APIKey: os.Getenv("OPENAI_API_KEY"), Model: database.EnvOr("OPENAI_MODEL", "gpt-5.4-mini")},
		Claude: Claude{
			APIKey:  os.Getenv("ANTHROPIC_API_KEY"),
			Model:   database.EnvOr("CLAUDE_VISION_MODEL", defaultClaudeVisionModel),
			Fixture: os.Getenv("CLAUDE_VISION_FIXTURE"),
		},
		AppCommit: appCommit(),
	}
	for index := range config.CORSOrigins {
		config.CORSOrigins[index] = strings.TrimSpace(config.CORSOrigins[index])
	}
	return config, nil
}

// ReadEnvFile parses KEY=value lines (# comments, optional "export ", quotes
// trimmed).
func ReadEnvFile(path string) (map[string]string, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(contents), "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "export ")
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" || strings.HasPrefix(name, "#") {
			continue
		}
		values[name] = strings.Trim(strings.TrimSpace(value), "\"'")
	}
	return values, nil
}

// loadEnvFile sets the variables of path that the environment does not set.
func loadEnvFile(path string) {
	values, err := ReadEnvFile(path)
	if err != nil {
		return
	}
	for name, value := range values {
		if os.Getenv(name) == "" {
			_ = os.Setenv(name, value)
		}
	}
}

// appCommit is Coolify's SOURCE_COMMIT, else the VCS revision Go embedded at
// build time.
func appCommit() string {
	if commit := os.Getenv("SOURCE_COMMIT"); commit != "" {
		return commit
	}
	if buildInfo, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range buildInfo.Settings {
			if setting.Key == "vcs.revision" {
				return setting.Value
			}
		}
	}
	return ""
}
