package post

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
)

const (
	MaxContentRunes    = 5000
	MaxMediaPerPost    = 4
	MaxAltTextRunes    = 500
	MaxSearchTextRunes = 8192
	DefaultPageLimit   = 20
	MaxPageLimit       = 50
)

var ErrInvalidCursor = errors.New("invalid pagination cursor")

type Cursor struct {
	CreatedAt time.Time `json:"t"`
	PostID    uuid.UUID `json:"id"`
}

func EncodeCursor(t time.Time, id uuid.UUID) string {
	raw, _ := json.Marshal(Cursor{CreatedAt: t.UTC(), PostID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func DecodeCursor(encoded string) (*Cursor, error) {
	encoded = strings.TrimSpace(encoded)
	if encoded == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	var c Cursor
	if err := json.Unmarshal(raw, &c); err != nil || c.CreatedAt.IsZero() || c.PostID == uuid.Nil {
		return nil, ErrInvalidCursor
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return &c, nil
}

// NormalizeSearchText normalizes Traditional Mongolian (stripping FVS1-4/MVS, folding NNBSP),
// Cyrillic, CJK, and Latin text for pg_trgm indexing.
func NormalizeSearchText(raw string) string {
	if raw == "" {
		return ""
	}
	s := norm.NFC.String(raw)

	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true

	for _, r := range s {
		switch r {
		case 0x180B, 0x180C, 0x180D, 0x180E, 0x180F,
			0x200B, 0x200C, 0x200D, 0xFEFF, 0x00AD:
			continue
		case 0x202F, 0x00A0:
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(unicode.ToLower(r))
		lastSpace = false
	}

	out := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(out) > MaxSearchTextRunes {
		out = string([]rune(out)[:MaxSearchTextRunes])
	}
	return out
}
