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

func TestExtractHashtags_MongolianDeduplicationAndURLSkip(t *testing.T) {
	t.Parallel()

	content := "ᠰᠠᠢᠨ #ᠮᠣᠩᠭᠣᠯ\u180B (#Монгол) #ᠮᠣᠩᠭᠣᠯ https://zuno.amjil.net/#anchor #123_ok"
	tags := ExtractHashtags(content)
	if len(tags) != 3 {
		t.Fatalf("expected 3 unique hashtags, got %+v", tags)
	}
	if tags[0].Normalized != "ᠮᠣᠩᠭᠣᠯ" || tags[0].Display != "ᠮᠣᠩᠭᠣᠯ\u180B" {
		t.Fatalf("unexpected first tag: %+v", tags[0])
	}
	if tags[1].Normalized != "монгол" {
		t.Fatalf("unexpected second tag: %+v", tags[1])
	}
	if tags[2].Normalized != "123_ok" {
		t.Fatalf("unexpected third tag: %+v", tags[2])
	}
}

func TestExtractMentions_IgnoresEmails(t *testing.T) {
	t.Parallel()

	content := "Hi @Amjilt, contact test@example.com or (@zuno_dev) and @amjilt!"
	mentions := ExtractMentions(content)
	if len(mentions) != 2 || mentions[0] != "amjilt" || mentions[1] != "zuno_dev" {
		t.Fatalf("unexpected mentions: %+v", mentions)
	}
}

func TestExtractMentions_MongolianFVSFolding(t *testing.T) {
	t.Parallel()

	content := "ᠰᠠᠢᠨ @ᠮᠣᠩᠭᠣᠯ\u180B ᠪᠠ @ᠮᠣᠩᠭᠣᠯ ᠮᠥᠨ @ᠪᠠᠢᠨ\u180Eᠠ!"
	mentions := ExtractMentions(content)
	if len(mentions) != 2 || mentions[0] != "ᠮᠣᠩᠭᠣᠯ" || mentions[1] != "ᠪᠠᠢᠨᠠ" {
		t.Fatalf("unexpected folded mentions: %+v", mentions)
	}
}

func TestHasTokenWithMinAlnum(t *testing.T) {
	t.Parallel()

	if HasTokenWithMinAlnum([]string{"###", "...", "a"}, 2) {
		t.Fatal("punctuation and single char should fail min alnum 2")
	}
	if !HasTokenWithMinAlnum([]string{"###", "ᠮᠣᠩ"}, 2) {
		t.Fatal("Mongolian token should satisfy min alnum 2")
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
