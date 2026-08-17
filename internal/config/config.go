package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"textaday/internal/model"
)

const defaultDictionaryURL = "https://github.com/caarmen/poet-assistant/raw/48b9991fcb23c3b0e324198bf42e6d16d2b8fc88/app/src/main/assets/poet_assistant.db"

type Config struct {
	DataDir                  string             `json:"data_dir"`
	Timezone                 string             `json:"timezone"`
	ManagementRoom           string             `json:"management_room"`
	SharedSpaceName          string             `json:"shared_space_name"`
	SharedSpaceDisplayName   string             `json:"shared_space_display_name"`
	DefaultDailyTime         string             `json:"default_daily_time"`
	MatrixHomeserver         string             `json:"matrix_homeserver"`
	MatrixAccessToken        string             `json:"matrix_access_token"`
	MatrixUserID             string             `json:"matrix_user_id"`
	MatrixCryptoPickleKey    string             `json:"matrix_crypto_pickle_key"`
	MatrixPublicAdminUserIDs []string           `json:"matrix_public_admin_user_ids,omitempty"`
	TextADayAIAPIKey         string             `json:"text_a_day_ai_api_key,omitempty"`
	TextADayAIModel          string             `json:"text_a_day_ai_model,omitempty"`
	TextADayAIURL            string             `json:"text_a_day_ai_url,omitempty"`
	QuoteAIAPIKey            string             `json:"quote_ai_api_key,omitempty"`
	QuoteAIModel             string             `json:"quote_ai_model,omitempty"`
	QuoteAIFallback          string             `json:"quote_ai_fallback_model,omitempty"`
	QuoteAIURL               string             `json:"quote_ai_url,omitempty"`
	Streams                  []model.StreamSpec `json:"streams"`
}

func Default() Config {
	configDir := DefaultConfigDir()
	return Config{
		DataDir:                filepath.Join(configDir, "data"),
		Timezone:               "UTC",
		ManagementRoom:         "textaday-management",
		SharedSpaceName:        "textaday-daily-streams",
		SharedSpaceDisplayName: "Text a day",
		DefaultDailyTime:       "09:00",
		Streams: []model.StreamSpec{
			{
				ID:        "text-a-day",
				Name:      "Text A Day",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Text A Day", Topic: "Daily literary text and summary", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "text_a_day", URL: "https://www.itssauquet.com/pilot", Format: "text-a-day"},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "quote-of-the-day",
				Name:      "Quote of the Day",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Quote of the Day", Topic: "Daily quote with quality filtering", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "09:15", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "quote_text", Path: filepath.Join(configDir, "quotes.csv")},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "word-of-the-day",
				Name:      "Word of the Day",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Word of the Day", Topic: "Daily vocab word, meaning, and sentence", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "vocab_csv", Path: filepath.Join(configDir, "vocab.csv"), KnownWordsPath: filepath.Join(configDir, "known_words.txt"), ExcludedPath: filepath.Join(configDir, "known_words.txt"), HistogramPath: filepath.Join(configDir, "word_histogram.csv"), DictionaryPath: filepath.Join(configDir, "dictionary.db"), RhymePath: filepath.Join(configDir, "dictionary.db"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
		},
	}
}

// DefaultConfigDir returns canonical local CLI storage. XDG_CONFIG_HOME is
// respected by os.UserConfigDir, so Unix users normally get ~/.config.
func DefaultConfigDir() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "text-a-day")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "text-a-day")
	}
	return filepath.Join(".", ".config", "text-a-day")
}

func DefaultConfigPath() string {
	return filepath.Join(DefaultConfigDir(), "config.yaml")
}

func fixturesBase() string {
	if base := os.Getenv("TEXTADAY_FIXTURES_DIR"); base != "" {
		return base
	}
	return "fixtures"
}

func Load(path string) (Config, error) {
	if path == "" {
		path = "textaday.json"
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := Default()
			if err := cfg.Save(path); err != nil {
				return Config{}, err
			}
			applyAIEnvironment(&cfg)
			return cfg, nil
		}
		return Config{}, err
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "data"
	}
	if cfg.Timezone == "" {
		cfg.Timezone = "UTC"
	}
	if cfg.ManagementRoom == "" {
		cfg.ManagementRoom = "textaday-management"
	}
	if cfg.SharedSpaceName == "" {
		cfg.SharedSpaceName = "textaday-daily-streams"
	}
	if cfg.SharedSpaceDisplayName == "" {
		cfg.SharedSpaceDisplayName = "Text a day"
	}
	if cfg.DefaultDailyTime == "" {
		cfg.DefaultDailyTime = "09:00"
	}
	applyAIEnvironment(&cfg)
	migrateTextADay(&cfg)
	migrateQuoteCorpus(&cfg)
	return cfg, nil
}

func (c Config) MatrixEnabled() bool {
	return c.MatrixHomeserver != "" && c.MatrixAccessToken != ""
}

func (c Config) Save(path string) error {
	if path == "" {
		path = "textaday.json"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return err
	}
	bytes, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, bytes, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (c Config) Validate() error {
	if len(c.Streams) == 0 {
		return errors.New("at least one stream is required")
	}
	if (c.MatrixHomeserver == "") != (c.MatrixAccessToken == "") {
		return errors.New("matrix homeserver and access token must be configured together")
	}
	if strings.TrimSpace(c.TextADayAIAPIKey) != "" {
		if strings.TrimSpace(c.TextADayAIModel) == "" {
			return errors.New("text-a-day AI model must be configured when API key is set")
		}
		if strings.TrimSpace(c.TextADayAIURL) == "" {
			return errors.New("text-a-day AI URL must be configured when API key is set")
		}
	}
	if strings.TrimSpace(c.QuoteAIAPIKey) != "" {
		if strings.TrimSpace(c.QuoteAIModel) == "" && strings.TrimSpace(c.TextADayAIModel) == "" {
			return errors.New("quote AI model must be configured when API key is set")
		}
		if strings.TrimSpace(c.QuoteAIURL) == "" && strings.TrimSpace(c.TextADayAIURL) == "" {
			return errors.New("quote AI URL must be configured when API key is set")
		}
	}
	if c.MatrixEnabled() {
		if strings.TrimSpace(c.MatrixUserID) == "" {
			return errors.New("matrix user id must be configured when Matrix is enabled")
		}
		if strings.TrimSpace(c.MatrixCryptoPickleKey) == "" {
			return errors.New("matrix crypto pickle key must be configured when Matrix is enabled")
		}
		for _, userID := range c.MatrixPublicAdminUserIDs {
			userID = strings.TrimSpace(userID)
			if userID == "" || !strings.HasPrefix(userID, "@") || !strings.Contains(userID, ":") {
				return fmt.Errorf("matrix public admin user ID %q must be a full Matrix ID such as @alice:example.com", userID)
			}
		}
	}
	seen := map[string]struct{}{}
	for _, stream := range c.Streams {
		if stream.ID == "" {
			return errors.New("stream id cannot be empty")
		}
		if _, ok := seen[stream.ID]; ok {
			return fmt.Errorf("duplicate stream id %q", stream.ID)
		}
		seen[stream.ID] = struct{}{}
		if stream.Room.Name == "" {
			return fmt.Errorf("stream %q missing room name", stream.ID)
		}
		if stream.Schedule.DailyAt == "" {
			return fmt.Errorf("stream %q missing daily_at schedule", stream.ID)
		}
		if stream.Enabled == nil || *stream.Enabled {
			switch strings.ToLower(strings.TrimSpace(stream.Source.Kind)) {
			case "csv", "quote_csv", "quote", "quote_text", "quote_plaintext", "vocab_csv", "vocab":
				if strings.TrimSpace(stream.Source.Path) == "" && strings.TrimSpace(stream.Source.URL) == "" {
					return fmt.Errorf("stream %q requires source path or URL", stream.ID)
				}
			}
		}
	}
	return nil
}

func applyAIEnvironment(cfg *Config) {
	if strings.TrimSpace(cfg.TextADayAIAPIKey) == "" {
		cfg.TextADayAIAPIKey = firstEnvironmentValue("TEXTADAY_AI_API_KEY", "TEXT_A_DAY_AI_API_KEY")
	}
	if strings.TrimSpace(cfg.TextADayAIModel) == "" {
		cfg.TextADayAIModel = firstEnvironmentValue("TEXTADAY_AI_MODEL", "TEXT_A_DAY_AI_MODEL")
	}
	if strings.TrimSpace(cfg.TextADayAIURL) == "" {
		cfg.TextADayAIURL = firstEnvironmentValue("TEXTADAY_AI_URL", "TEXT_A_DAY_AI_URL")
	}
	if strings.TrimSpace(cfg.QuoteAIAPIKey) == "" {
		cfg.QuoteAIAPIKey = firstEnvironmentValue("TEXTADAY_QUOTE_AI_API_KEY", "TEXTADAY_AI_API_KEY", "TEXT_A_DAY_AI_API_KEY")
	}
	if strings.TrimSpace(cfg.QuoteAIModel) == "" {
		cfg.QuoteAIModel = firstEnvironmentValue("TEXTADAY_QUOTE_AI_MODEL", "TEXTADAY_AI_MODEL", "TEXT_A_DAY_AI_MODEL")
	}
	if strings.TrimSpace(cfg.QuoteAIURL) == "" {
		cfg.QuoteAIURL = firstEnvironmentValue("TEXTADAY_QUOTE_AI_URL", "TEXTADAY_AI_URL", "TEXT_A_DAY_AI_URL")
	}
}

func firstEnvironmentValue(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

func (c Config) Location() (*time.Location, error) {
	if c.Timezone == "" {
		return time.UTC, nil
	}
	return time.LoadLocation(c.Timezone)
}

func migrateTextADay(cfg *Config) {
	for i := range cfg.Streams {
		if cfg.Streams[i].ID != "text-a-day" {
			continue
		}
		if cfg.Streams[i].Source.Kind == "html" || cfg.Streams[i].Source.Kind == "" {
			cfg.Streams[i].Source.Kind = "text_a_day"
		}
		if cfg.Streams[i].Source.URL == "" {
			cfg.Streams[i].Source.URL = "https://www.itssauquet.com/pilot"
		}
		cfg.Streams[i].Source.Path = ""
	}
}

func migrateQuoteCorpus(cfg *Config) {
	for i := range cfg.Streams {
		if cfg.Streams[i].ID != "quote-of-the-day" {
			continue
		}
		if cfg.Streams[i].Source.Kind == "quote_csv" || cfg.Streams[i].Source.Kind == "quote" || cfg.Streams[i].Source.Kind == "csv" {
			cfg.Streams[i].Source.Kind = "quote_text"
		}
		if cfg.Streams[i].Source.Path == "quote_of_the_day.csv" {
			cfg.Streams[i].Source.Path = ""
		}
	}
}
