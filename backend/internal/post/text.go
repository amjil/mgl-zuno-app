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

	"mgl-zuno-app/internal/user"
)

const (
	MaxContentRunes    = 5000
	MaxMediaPerPost    = 4
	MaxAltTextRunes    = 500
	MaxSearchTextRunes = 8192
	MaxQueryRunes      = 100
	MaxQueryTokens     = 5
	MaxHashtagsPerPost = 20
	MaxHashtagRunes    = 64
	MaxMentionsPerPost = 20
	DefaultPageLimit   = 20
	MaxPageLimit       = 50
)

var ErrInvalidCursor = errors.New("invalid pagination cursor")

type Cursor struct {
	CreatedAt time.Time `json:"t"`
	PostID    uuid.UUID `json:"id"`
}

type ExtractedHashtag struct {
	Display    string
	Normalized string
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
// Cyrillic, CJK, and Latin text for pg_trgm indexing and querying.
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

// NormalizeHashtag strips leading '#', Mongolian FVS1-4/MVS, zero-width chars, and folds case.
func NormalizeHashtag(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "#")
	if s == "" {
		return ""
	}
	s = norm.NFC.String(s)

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case 0x180B, 0x180C, 0x180D, 0x180E, 0x180F,
			0x200B, 0x200C, 0x200D, 0xFEFF, 0x00AD:
			continue
		}
		if unicode.IsSpace(r) {
			return ""
		}
		b.WriteRune(unicode.ToLower(r))
	}
	out := b.String()
	if AlnumRuneLen(out) == 0 || utf8.RuneCountInString(out) > MaxHashtagRunes {
		return ""
	}
	return out
}

// ExtractHashtags scans post content for #tags, supporting Traditional Mongolian (with internal FVS/MVS),
// Cyrillic, CJK, and Latin scripts while ignoring URL fragments like https://example.com/#id.
func ExtractHashtags(content string) []ExtractedHashtag {
	if !strings.ContainsRune(content, '#') {
		return nil
	}
	runes := []rune(norm.NFC.String(content))
	seen := make(map[string]struct{})
	out := make([]ExtractedHashtag, 0, 4)

	for i := 0; i < len(runes); i++ {
		if runes[i] != '#' {
			continue
		}
		if i > 0 && !isTagBoundaryBefore(runes[i-1]) {
			continue
		}
		j := i + 1
		for j < len(runes) && isHashtagRune(runes[j]) {
			j++
		}
		if j == i+1 {
			continue
		}

		display := strings.TrimRight(string(runes[i+1:j]), "_")
		if display == "" || utf8.RuneCountInString(display) > MaxHashtagRunes {
			i = j - 1
			continue
		}
		normTag := NormalizeHashtag(display)
		if normTag == "" {
			i = j - 1
			continue
		}
		if _, dup := seen[normTag]; !dup {
			seen[normTag] = struct{}{}
			out = append(out, ExtractedHashtag{
				Display:    display,
				Normalized: normTag,
			})
			if len(out) >= MaxHashtagsPerPost {
				break
			}
		}
		i = j - 1
	}
	return out
}

// ExtractMentions scans post content for @username tokens while ignoring email addresses (e.g. a@b.com).
func ExtractMentions(content string) []string {
	if !strings.ContainsRune(content, '@') {
		return nil
	}
	runes := []rune(norm.NFC.String(content))
	seen := make(map[string]struct{})
	out := make([]string, 0, 4)

	for i := 0; i < len(runes); i++ {
		if runes[i] != '@' {
			continue
		}
		if i > 0 && !isTagBoundaryBefore(runes[i-1]) {
			continue
		}
		j := i + 1
		for j < len(runes) && isMentionRune(runes[j]) {
			j++
		}
		if j == i+1 {
			continue
		}

		token := strings.Trim(string(runes[i+1:j]), "_-")
		normUser := strings.Trim(user.NormalizeUsername(token), "_-")
		n := utf8.RuneCountInString(normUser)
		if n < 3 || n > 32 {
			i = j - 1
			continue
		}
		if _, dup := seen[normUser]; !dup {
			seen[normUser] = struct{}{}
			out = append(out, normUser)
			if len(out) >= MaxMentionsPerPost {
				break
			}
		}
		i = j - 1
	}
	return out
}

func ParseSearchTokens(rawQuery string) []string {
	normQ := NormalizeSearchText(rawQuery)
	if normQ == "" {
		return nil
	}
	if utf8.RuneCountInString(normQ) > MaxQueryRunes {
		normQ = string([]rune(normQ)[:MaxQueryRunes])
	}
	parts := strings.Fields(normQ)
	if len(parts) > MaxQueryTokens {
		parts = parts[:MaxQueryTokens]
	}
	return parts
}

func EscapeLike(token string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(token)
}

func AlnumRuneLen(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

func HasTokenWithMinAlnum(tokens []string, min int) bool {
	for _, t := range tokens {
		if AlnumRuneLen(t) >= min {
			return true
		}
	}
	return false
}

func isTagBoundaryBefore(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '(', '[', '{', '"', '\'', '«', '「', '『', '（', '【', ',', ';', '、', '，', '。', '᠂', '᠃':
		return true
	}
	return false
}

func isHashtagRune(r rune) bool {
	if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_' {
		return true
	}
	// Preserve Mongolian FVS1-4 & MVS inside hashtag words
	return r >= 0x180B && r <= 0x180F
}

func isMentionRune(r rune) bool {
	if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
		return true
	}
	return r >= 0x180B && r <= 0x180F
}
