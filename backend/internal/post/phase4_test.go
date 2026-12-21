package post

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPopularCursorRoundTrip(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	id := uuid.New()
	tok := EncodePopularCursor(42, ts, id)

	got, err := DecodePopularCursor(tok)
	if err != nil {
		t.Fatalf("DecodePopularCursor failed: %v", err)
	}
	if got.Score != 42 || !got.CreatedAt.Equal(ts) || got.PostID != id {
		t.Fatalf("cursor mismatch: %+v", got)
	}
	if _, err := DecodePopularCursor("invalid!!!"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("expected ErrInvalidCursor, got %v", err)
	}
}

func TestParseExploreWindowInterval(t *testing.T) {
	t.Parallel()

	if got, err := parseExploreWindowInterval("7d"); err != nil || got != "7 days" {
		t.Fatalf("got %q err=%v", got, err)
	}
	if got, err := parseExploreWindowInterval(""); err != nil || got != "30 days" {
		t.Fatalf("got %q err=%v", got, err)
	}
	if got, err := parseExploreWindowInterval("all"); err != nil || got != "" {
		t.Fatalf("got %q err=%v", got, err)
	}
	if _, err := parseExploreWindowInterval("99d"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}
