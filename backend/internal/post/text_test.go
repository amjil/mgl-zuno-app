package post

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNormalizeSearchText(t *testing.T) {
	t.Parallel()

	if got := NormalizeSearchText("  ᠮᠣᠩᠭᠣᠯ\u180B ᠤᠯᠤᠰ\u202Fᠤᠨ ᠪᠠᠢᠨ\u180Eᠠ  ZUNO "); got != "ᠮᠣᠩᠭᠣᠯ ᠤᠯᠤᠰ ᠤᠨ ᠪᠠᠢᠨᠠ zuno" {
		t.Fatalf("unexpected normalized text: %q", got)
	}
	if got := NormalizeSearchText("Таны\tдуу\nхоолой"); got != "таны дуу хоолой" {
		t.Fatalf("unexpected cyrillic normalized text: %q", got)
	}
}

func TestPostCursorRoundTrip(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 12, 21, 8, 30, 0, 123000000, time.UTC)
	id := uuid.New()

	tok := EncodeCursor(ts, id)
	got, err := DecodeCursor(tok)
	if err != nil {
		t.Fatalf("DecodeCursor failed: %v", err)
	}
	if !got.CreatedAt.Equal(ts) || got.PostID != id {
		t.Fatalf("cursor mismatch: %+v", got)
	}
	if _, err := DecodeCursor("bad!!!"); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("expected ErrInvalidCursor, got %v", err)
	}
}
