package user

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"mgl-zuno-app/internal/storageclient"
)

var (
	ErrNotFound           = errors.New("user not found")
	ErrInvalidInput       = errors.New("invalid input")
	ErrUsernameTaken      = errors.New("username already taken")
	ErrInvalidMedia       = errors.New("invalid or unauthorized media")
	ErrStorageUnavailable = errors.New("storage service unavailable")
)

var reservedUsernames = map[string]bool{
	"me":            true,
	"admin":         true,
	"home":          true,
	"explore":       true,
	"notifications": true,
	"messages":      true,
	"search":        true,
	"settings":      true,
	"login":         true,
	"logout":        true,
	"zuno":          true,
	"amjil":         true,
}

type Profile struct {
	UserID         uuid.UUID  `json:"user_id"`
	Username       string     `json:"username"`
	DisplayName    string     `json:"display_name"`
	Bio            string     `json:"bio"`
	AvatarFileID   *uuid.UUID `json:"avatar_file_id,omitempty"`
	AvatarURL      string     `json:"avatar_url,omitempty"`
	CoverFileID    *uuid.UUID `json:"cover_file_id,omitempty"`
	CoverURL       string     `json:"cover_url,omitempty"`
	Website        string     `json:"website,omitempty"`
	Location       string     `json:"location,omitempty"`
	IsPrivate      bool       `json:"is_private"`
	Status         string     `json:"status"`
	FollowerCount  int64      `json:"follower_count"`
	FollowingCount int64      `json:"following_count"`
	PostCount      int64      `json:"post_count"`
	CreatedAt      time.Time  `json:"created_at"`

	// Viewer-relative flags (populated when an authenticated viewer inspects another profile)
	IsFollowing  bool `json:"is_following,omitempty"`
	IsFollowedBy bool `json:"is_followed_by,omitempty"`
	IsBlocked    bool `json:"is_blocked,omitempty"`
}

type UpdateProfileInput struct {
	Username     *string    `json:"username,omitempty"`
	DisplayName  *string    `json:"display_name,omitempty"`
	Bio          *string    `json:"bio,omitempty"`
	Website      *string    `json:"website,omitempty"`
	Location     *string    `json:"location,omitempty"`
	AvatarFileID *uuid.UUID `json:"avatar_file_id,omitempty"`
	ClearAvatar  bool       `json:"clear_avatar,omitempty"`
	CoverFileID  *uuid.UUID `json:"cover_file_id,omitempty"`
	ClearCover   bool       `json:"clear_cover,omitempty"`
	IsPrivate    *bool      `json:"is_private,omitempty"`
}

type Service struct {
	db      *pgxpool.Pool
	storage storageclient.Client
}

func NewService(db *pgxpool.Pool, storage storageclient.Client) *Service {
	return &Service{db: db, storage: storage}
}

func (s *Service) GetMe(ctx context.Context, userID uuid.UUID) (*Profile, error) {
	return s.GetByID(ctx, &userID, userID)
}

// ResolveUserID resolves either a UUID string or a username to an active user_id.
func (s *Service) ResolveUserID(ctx context.Context, identifier string) (uuid.UUID, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return uuid.Nil, ErrNotFound
	}
	if id, err := uuid.Parse(identifier); err == nil && id != uuid.Nil {
		var exists bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE user_id = $1 AND status = 'active')`, id).Scan(&exists); err != nil {
			return uuid.Nil, err
		}
		if !exists {
			return uuid.Nil, ErrNotFound
		}
		return id, nil
	}

	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT user_id FROM users
		WHERE normalized_username = $1 AND status = 'active'
	`, strings.ToLower(identifier)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

func (s *Service) GetByIdentifier(ctx context.Context, viewerID *uuid.UUID, identifier string) (*Profile, error) {
	targetID, err := s.ResolveUserID(ctx, identifier)
	if err != nil {
		return nil, err
	}
	return s.GetByID(ctx, viewerID, targetID)
}

func (s *Service) GetByID(ctx context.Context, viewerID *uuid.UUID, targetID uuid.UUID) (*Profile, error) {
	var p Profile
	err := s.db.QueryRow(ctx, `
		SELECT user_id, username, display_name, bio, avatar_file_id, cover_file_id,
		       website, location, is_private, status,
		       follower_count, following_count, post_count, created_at
		FROM users
		WHERE user_id = $1 AND status = 'active'
	`, targetID).Scan(
		&p.UserID, &p.Username, &p.DisplayName, &p.Bio, &p.AvatarFileID, &p.CoverFileID,
		&p.Website, &p.Location, &p.IsPrivate, &p.Status,
		&p.FollowerCount, &p.FollowingCount, &p.PostCount, &p.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	s.attachMediaURLs(&p, viewerID)

	if viewerID != nil && *viewerID != uuid.Nil && *viewerID != targetID {
		_ = s.db.QueryRow(ctx, `
			SELECT
				EXISTS(SELECT 1 FROM follows WHERE follower_id = $1 AND following_id = $2),
				EXISTS(SELECT 1 FROM follows WHERE follower_id = $2 AND following_id = $1),
				EXISTS(SELECT 1 FROM user_blocks WHERE blocker_id = $1 AND blocked_id = $2)
		`, *viewerID, targetID).Scan(&p.IsFollowing, &p.IsFollowedBy, &p.IsBlocked)
	}
	return &p, nil
}

func (s *Service) UpdateMe(ctx context.Context, userID uuid.UUID, in UpdateProfileInput) (*Profile, error) {
	cur, err := s.GetByID(ctx, &userID, userID)
	if err != nil {
		return nil, err
	}

	username := cur.Username
	normUsername := strings.ToLower(cur.Username)
	if in.Username != nil {
		cleaned, norm, err := ValidateUsername(*in.Username)
		if err != nil {
			return nil, err
		}
		username = cleaned
		normUsername = norm
	}

	displayName := cur.DisplayName
	if in.DisplayName != nil {
		d := strings.TrimSpace(*in.DisplayName)
		if d == "" || utf8.RuneCountInString(d) > 100 {
			return nil, fmt.Errorf("%w: display_name must be 1..100 characters", ErrInvalidInput)
		}
		displayName = d
	}

	bio := cur.Bio
	if in.Bio != nil {
		b := strings.TrimSpace(*in.Bio)
		if utf8.RuneCountInString(b) > 500 {
			return nil, fmt.Errorf("%w: bio exceeds 500 characters", ErrInvalidInput)
		}
		bio = b
	}

	website := cur.Website
	if in.Website != nil {
		w, err := ValidateWebsite(*in.Website)
		if err != nil {
			return nil, err
		}
		website = w
	}

	location := cur.Location
	if in.Location != nil {
		loc := strings.TrimSpace(*in.Location)
		if utf8.RuneCountInString(loc) > 255 {
			return nil, fmt.Errorf("%w: location exceeds 255 characters", ErrInvalidInput)
		}
		location = loc
	}

	isPrivate := cur.IsPrivate
	if in.IsPrivate != nil {
		isPrivate = *in.IsPrivate
	}

	avatarID := cur.AvatarFileID
	coverID := cur.CoverFileID
	var toVerify []uuid.UUID

	if in.ClearAvatar {
		avatarID = nil
	} else if in.AvatarFileID != nil {
		if *in.AvatarFileID == uuid.Nil {
			return nil, fmt.Errorf("%w: invalid avatar_file_id", ErrInvalidInput)
		}
		if cur.AvatarFileID == nil || *cur.AvatarFileID != *in.AvatarFileID {
			toVerify = append(toVerify, *in.AvatarFileID)
		}
		avatarID = in.AvatarFileID
	}

	if in.ClearCover {
		coverID = nil
	} else if in.CoverFileID != nil {
		if *in.CoverFileID == uuid.Nil {
			return nil, fmt.Errorf("%w: invalid cover_file_id", ErrInvalidInput)
		}
		if cur.CoverFileID == nil || *cur.CoverFileID != *in.CoverFileID {
			toVerify = append(toVerify, *in.CoverFileID)
		}
		coverID = in.CoverFileID
	}

	// Verify newly attached profile images outside any DB transaction.
	if len(toVerify) > 0 {
		if s.storage == nil {
			return nil, ErrStorageUnavailable
		}
		verifyCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, verifyErr := s.storage.VerifyImages(verifyCtx, userID, toVerify)
		cancel()
		if verifyErr != nil {
			if errors.Is(verifyErr, storageclient.ErrInvalidAttachment) {
				return nil, ErrInvalidMedia
			}
			return nil, ErrStorageUnavailable
		}
	}

	_, err = s.db.Exec(ctx, `
		UPDATE users
		SET username = $2,
		    normalized_username = $3,
		    display_name = $4,
		    bio = $5,
		    website = $6,
		    location = $7,
		    avatar_file_id = $8,
		    cover_file_id = $9,
		    is_private = $10,
		    updated_at = NOW()
		WHERE user_id = $1 AND status = 'active'
	`, userID, username, normUsername, displayName, bio, website, location, avatarID, coverID, isPrivate)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrUsernameTaken
		}
		return nil, err
	}

	return s.GetByID(ctx, &userID, userID)
}

func (s *Service) attachMediaURLs(p *Profile, viewerID *uuid.UUID) {
	if s.storage == nil {
		return
	}
	if p.AvatarFileID != nil {
		p.AvatarURL = s.storage.BuildImageURL(*p.AvatarFileID, "thumbnail", viewerID, false)
	}
	if p.CoverFileID != nil {
		p.CoverURL = s.storage.BuildImageURL(*p.CoverFileID, "medium", viewerID, false)
	}
}

// ValidateUsername checks handle length (3..32 runes), allowed characters (letters/digits/_/-), and reserved routes.
func ValidateUsername(raw string) (string, string, error) {
	s := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(s)
	if n < 3 || n > 32 {
		return "", "", fmt.Errorf("%w: username must be 3..32 characters", ErrInvalidInput)
	}
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			if (i == 0 || i == len(s)-1) && (r == '_' || r == '-') {
				return "", "", fmt.Errorf("%w: username cannot start or end with _ or -", ErrInvalidInput)
			}
			continue
		}
		return "", "", fmt.Errorf("%w: username contains invalid character", ErrInvalidInput)
	}
	norm := strings.ToLower(s)
	if reservedUsernames[norm] {
		return "", "", fmt.Errorf("%w: username is reserved", ErrInvalidInput)
	}
	return s, norm, nil
}

// ValidateWebsite permits empty string or valid http(s) URLs only.
func ValidateWebsite(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if len(s) > 500 || strings.ContainsAny(s, "\r\n\t\x00") {
		return "", fmt.Errorf("%w: invalid website url", ErrInvalidInput)
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%w: website must be an http or https url", ErrInvalidInput)
	}
	return s, nil
}
