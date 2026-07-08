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

type Config struct {
	DataDir                  string             `json:"data_dir"`
	Timezone                 string             `json:"timezone"`
	ManagementRoom           string             `json:"management_room"`
	SharedSpaceName          string             `json:"shared_space_name"`
	DefaultDailyTime         string             `json:"default_daily_time"`
	MatrixHomeserver         string             `json:"matrix_homeserver"`
	MatrixAccessToken        string             `json:"matrix_access_token"`
	MatrixUserID             string             `json:"matrix_user_id"`
	TextADayOpenRouterAPIKey string             `json:"text_a_day_openrouter_api_key,omitempty"`
	TextADayOpenRouterModel  string             `json:"text_a_day_openrouter_model,omitempty"`
	Streams                  []model.StreamSpec `json:"streams"`
}

func Default() Config {
	fixtures := fixturesBase()
	return Config{
		DataDir:          "data",
		Timezone:         "UTC",
		ManagementRoom:   "textaday-management",
		SharedSpaceName:  "textaday-daily-streams",
		DefaultDailyTime: "09:00",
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
				Source:    model.SourceSpec{Kind: "quote_text", Path: "quote_of_the_day.txt"},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "word-of-the-day",
				Name:      "Word of the Day",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Word of the Day", Topic: "Daily vocab word, meaning, and sentence", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "09:30", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "vocab_csv", Path: filepath.Join(fixtures, "vocab.csv"), KnownWordsPath: filepath.Join(fixtures, "known_words.txt"), ExcludedPath: filepath.Join(fixtures, "known_words.txt"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "today-in-history",
				Name:      "Today in History",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Today in History", Topic: "Daily historical bite", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "09:45", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "json", Path: filepath.Join(fixtures, "history.json"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "news-brief",
				Name:      "News Brief",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "News Brief", Topic: "Fresh clustered news summary", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "10:00", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "json", Path: filepath.Join(fixtures, "news.json"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "apod",
				Name:      "NASA APOD",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "NASA APOD", Topic: "Astronomy picture and caption", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "10:15", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "json", Path: filepath.Join(fixtures, "apod.json"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "foreign-language-word",
				Name:      "Foreign Language Word",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Foreign Language Word", Topic: "Daily vocabulary practice", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "10:30", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "json", Path: filepath.Join(fixtures, "language.json"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "math-concept",
				Name:      "Math Concept",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Math Concept", Topic: "Daily math bite", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "10:45", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "json", Path: filepath.Join(fixtures, "math.json"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "science-concept",
				Name:      "Science Concept",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Science Concept", Topic: "Daily science bite", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "11:00", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "json", Path: filepath.Join(fixtures, "science.json"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "weather-brief",
				Name:      "Weather Brief",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Weather Brief", Topic: "Useful daily weather brief", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "11:15", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "json", Path: filepath.Join(fixtures, "weather.json"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "market-brief",
				Name:      "Market Brief",
				Kind:      model.StreamKindPublic,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Market Brief", Topic: "Useful daily market brief", Kind: string(model.StreamKindPublic)},
				Schedule:  model.ScheduleSpec{DailyAt: "11:30", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "json", Path: filepath.Join(fixtures, "market.json"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "book-bites",
				Name:      "Book Bites",
				Kind:      model.StreamKindPrivate,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Book Bites", Topic: "Slow steady reading progress", Kind: string(model.StreamKindPrivate)},
				Schedule:  model.ScheduleSpec{DailyAt: "12:00", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "book", Path: filepath.Join(fixtures, "book.txt"), WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
			{
				ID:        "anki-drill",
				Name:      "Anki Drill",
				Kind:      model.StreamKindPrivate,
				Enabled:   model.BoolPtr(true),
				Room:      model.RoomSpec{Name: "Anki Drill", Topic: "Study cards with feedback", Kind: string(model.StreamKindPrivate)},
				Schedule:  model.ScheduleSpec{DailyAt: "12:15", Timezone: "UTC"},
				Source:    model.SourceSpec{Kind: "anki_csv", Path: filepath.Join(fixtures, "anki.csv"), Metadata: map[string]string{"presentation_mode": "multiple_choice", "choices": "red|blue|green|yellow"}, WeightBias: 1.0},
				Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128},
			},
		},
	}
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
	if cfg.DefaultDailyTime == "" {
		cfg.DefaultDailyTime = "09:00"
	}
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
	}
	return nil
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
		if cfg.Streams[i].Source.Path == "" || strings.HasSuffix(cfg.Streams[i].Source.Path, "quote_of_the_day.csv") {
			cfg.Streams[i].Source.Path = "quote_of_the_day.txt"
		}
	}
}
