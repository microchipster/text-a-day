package feeds

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"strings"

	"textaday/internal/model"
	"textaday/internal/presentation"
)

type AnkiSource struct {
	Spec model.SourceSpec
}

func (a *AnkiSource) Describe() string { return "anki" }

func (a *AnkiSource) Candidates(_ context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	if a.Spec.Path == "" {
		return nil, state, fmt.Errorf("anki source missing path")
	}
	raw, err := os.Open(a.Spec.Path)
	if err != nil {
		return nil, state, err
	}
	defer raw.Close()
	reader := csv.NewReader(raw)
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, state, err
	}
	items := make([]model.Candidate, 0, len(records))
	for i, record := range records {
		if len(record) == 0 {
			continue
		}
		itemID := fmt.Sprintf("%s:%d", a.Spec.Path, i)
		front := field(record, 0)
		back := field(record, 1)
		tags := []string{}
		if len(record) > 2 {
			tags = strings.FieldsFunc(record[2], func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
		}
		mode := presentation.Mode(a.Spec.Metadata["presentation_mode"])
		choices := strings.Split(a.Spec.Metadata["choices"], "|")
		messages := presentation.Render(presentation.Card{Front: front, Back: back, Choices: choices, Mode: mode})
		items = append(items, model.Candidate{SourceID: a.Spec.Path, ItemID: itemID, Title: front, Body: strings.Join(messages, "\n\n"), Messages: messages, Tags: tags, Weight: 1 + a.Spec.WeightBias, Metadata: map[string]string{"front": front, "back": back, "mode": string(mode)}})
	}
	return items, state, nil
}
