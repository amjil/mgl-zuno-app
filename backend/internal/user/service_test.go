package user

import (
	"errors"
	"testing"
)

func TestValidateUsername(t *testing.T) {
	t.Parallel()

	for _, valid := range []string{"amjilt", "zuno_user-1", "ᠮᠣᠩᠭᠣᠯ", "монгол_2026"} {
		if _, _, err := ValidateUsername(valid); err != nil {
			t.Fatalf("expected %q valid, got %v", valid, err)
		}
	}

	for _, invalid := range []string{"ab", "me", "admin", "_bad", "bad-", "has space", "a/b"} {
		if _, _, err := ValidateUsername(invalid); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected %q invalid, got %v", invalid, err)
		}
	}
}

func TestValidateWebsite(t *testing.T) {
	t.Parallel()

	if got, err := ValidateWebsite(""); err != nil || got != "" {
		t.Fatalf("empty website should pass, got %q err=%v", got, err)
	}
	if got, err := ValidateWebsite("https://zuno.amjil.net/@amjil"); err != nil || got == "" {
		t.Fatalf("valid https url failed: %v", err)
	}
	for _, bad := range []string{"javascript:alert(1)", "ftp://example.com", "not-a-url"} {
		if _, err := ValidateWebsite(bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected %q rejected, got %v", bad, err)
		}
	}
}
