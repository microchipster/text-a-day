package app

import (
	"strings"
	"testing"

	"textaday/internal/model"
)

func TestWordSentenceLooksComplete(t *testing.T) {
	cases := map[string]bool{
		"": false,
		"He had girded himself with his sword and gone forth to the": false,
		"He girded himself for the fight.":                           true,
		"“Is that so?”":                                              true,
		"Really!":                                                    true,
	}
	for sentence, want := range cases {
		if got := wordSentenceLooksComplete(sentence); got != want {
			t.Fatalf("wordSentenceLooksComplete(%q) = %v, want %v", sentence, got, want)
		}
	}
}

func TestFormatWordBodyHidesIncompleteSentence(t *testing.T) {
	body := formatWordBody(model.Candidate{Metadata: map[string]string{
		"word":           "gird",
		"definition":     "prepare oneself for a military confrontation",
		"meaning":        "prepare oneself for a military confrontation",
		"sentence":       "He had girded himself with his sword and gone forth to the",
		"example_source": "Barchester Towers — Anthony Trollope",
	}})
	if strings.Contains(body, "Example sentence") || strings.Contains(body, "Barchester") {
		t.Fatalf("incomplete sentence leaked into body: %q", body)
	}
}

func TestMergeRefreshedWordMetadataRepairsIncompleteSentence(t *testing.T) {
	merged := mergeRefreshedWordMetadata(
		map[string]string{"sentence": "He girded himself for the fight.", "example_source": "Book"},
		map[string]string{"sentence": "He girded himself for the", "example_source": "Old Book", "pronunciation": "/ɡɜːrd/"},
	)
	if merged["sentence"] != "He girded himself for the fight." || merged["example_source"] != "Book" {
		t.Fatalf("incomplete cached sentence was not repaired: %+v", merged)
	}
	if merged["pronunciation"] != "/ɡɜːrd/" {
		t.Fatalf("cached enrichment was lost: %+v", merged)
	}
}
