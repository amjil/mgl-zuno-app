package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	busoutbox "github.com/amjil/mgl-event-bus/pkg/outbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"mgl-zuno-app/internal/events"
	"mgl-zuno-app/internal/group"
	"mgl-zuno-app/internal/messagingauthz"
	"mgl-zuno-app/internal/post"
	"mgl-zuno-app/internal/social"
	"mgl-zuno-app/internal/storageclient"
	"mgl-zuno-app/internal/user"
)

// ---------- Test Doubles ----------

type fakeStorageClient struct{}

func (f *fakeStorageClient) VerifyImages(_ context.Context, _ uuid.UUID, fileIDs []uuid.UUID) (map[uuid.UUID]storageclient.VerifiedMeta, error) {
	out := make(map[uuid.UUID]storageclient.VerifiedMeta, len(fileIDs))
	for _, id := range fileIDs {
		out[id] = storageclient.VerifiedMeta{
			ObjectID: id,
			Metadata: map[string]any{"mime_type": "image/png", "width": 800, "height": 600},
		}
	}
	return out, nil
}

func (f *fakeStorageClient) BuildImageURL(fileID uuid.UUID, variant string, viewerID *uuid.UUID, needsGrant bool) string {
	base := fmt.Sprintf("http://storage.test/api/v1/images/%s/%s", fileID.String(), variant)
	if needsGrant && viewerID != nil && *viewerID != uuid.Nil {
		return base + "?grant=test-signed-grant"
	}
	return base
}

type fakeTokenInvalidator struct {
	mu          sync.Mutex
	invalidated map[uuid.UUID]int
}

func newFakeInvalidator() *fakeTokenInvalidator {
	return &fakeTokenInvalidator{invalidated: make(map[uuid.UUID]int)}
}

func (f *fakeTokenInvalidator) InvalidateUser(uid uuid.UUID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.invalidated[uid]++
}

func (f *fakeTokenInvalidator) Count(uid uuid.UUID) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.invalidated[uid]
}

// ---------- Integration Harness ----------

type testEnv struct {
	t           *testing.T
	pool        *pgxpool.Pool
	storage     *fakeStorageClient
	invalidator *fakeTokenInvalidator
	pub         *events.Publisher
	userSvc     *user.Service
	socialSvc   *social.Service
	postSvc     *post.Service

	mu       sync.Mutex
	userIDs  []uuid.UUID
	tagNorms []string
	started  time.Time
}

func openTestEnv(t *testing.T) *testEnv {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration tests")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("pool.Ping: %v", err)
	}

	for _, tbl := range []string{"users", "posts", "dm_conversations", "groups", "post_bookmarks", "outbox_events"} {
		var reg *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)`, "public."+tbl).Scan(&reg); err != nil || reg == nil {
			pool.Close()
			t.Fatalf("missing table %q (run `make migrate` on TEST_DATABASE_URL first): err=%v", tbl, err)
		}
	}

	var trigrams []string
	if err := pool.QueryRow(ctx, `SELECT show_trgm('ᠮᠣᠩᠭᠣᠯ')`).Scan(&trigrams); err == nil && len(trigrams) == 0 {
		t.Log("WARNING: show_trgm('ᠮᠣᠩᠭᠣᠯ') returned empty on current DB locale; consider PostgreSQL 15+ LOCALE_PROVIDER=icu")
	}

	storage := &fakeStorageClient{}
	invalidator := newFakeInvalidator()
	outboxStore := busoutbox.NewStore(pool)
	pub := events.NewPublisher(outboxStore, nil, "", "", nil)

	env := &testEnv{
		t:           t,
		pool:        pool,
		storage:     storage,
		invalidator: invalidator,
		pub:         pub,
		userSvc:     user.NewService(pool, storage),
		socialSvc:   social.NewService(pool, storage, invalidator, pub),
		postSvc:     post.NewService(pool, storage, pub),
		started:     time.Now().UTC().Add(-time.Second),
	}

	t.Cleanup(func() {
		env.cleanup()
		pool.Close()
	})
	return env
}

func (e *testEnv) createUser(prefix, displayName string) uuid.UUID {
	e.t.Helper()
	uid := uuid.New()
	suffix := strings.ReplaceAll(uid.String()[:8], "-", "")
	username := fmt.Sprintf("%s_%s", prefix, suffix)
	if displayName == "" {
		displayName = username
	}
	_, err := e.pool.Exec(context.Background(), `
		INSERT INTO users (user_id, username, normalized_username, display_name, status)
		VALUES ($1, $2, $3, $4, 'active')
	`, uid, username, strings.ToLower(username), displayName)
	if err != nil {
		e.t.Fatalf("seed user %s: %v", username, err)
	}
	e.mu.Lock()
	e.userIDs = append(e.userIDs, uid)
	e.mu.Unlock()
	return uid
}

func (e *testEnv) trackHashtag(norm string) {
	e.mu.Lock()
	e.tagNorms = append(e.tagNorms, norm)
	e.mu.Unlock()
}

func (e *testEnv) usernameOf(uid uuid.UUID) string {
	e.t.Helper()
	var name string
	if err := e.pool.QueryRow(context.Background(), `SELECT username FROM users WHERE user_id = $1`, uid).Scan(&name); err != nil {
		e.t.Fatalf("load username: %v", err)
	}
	return name
}

func (e *testEnv) countOutboxBySubjectAndNeedle(subject, needle string) int {
	e.t.Helper()
	var cnt int
	err := e.pool.QueryRow(context.Background(), `
		SELECT COUNT(*)::int
		FROM outbox_events
		WHERE subject = $1
		  AND created_at >= $2
		  AND payload::text LIKE '%' || $3 || '%'
	`, subject, e.started, needle).Scan(&cnt)
	if err != nil {
		e.t.Fatalf("query outbox_events: %v", err)
	}
	return cnt
}

func (e *testEnv) cleanup() {
	ctx := context.Background()
	e.mu.Lock()
	uids := append([]uuid.UUID(nil), e.userIDs...)
	tags := append([]string(nil), e.tagNorms...)
	e.mu.Unlock()

	if len(uids) == 0 {
		return
	}

	for _, uid := range uids {
		_, _ = e.pool.Exec(ctx, `
			DELETE FROM outbox_events
			WHERE created_at >= $1 AND payload::text LIKE '%' || $2 || '%'
		`, e.started, uid.String())
	}

	_, _ = e.pool.Exec(ctx, `
		DELETE FROM reports
		WHERE reporter_id = ANY($1)
		   OR target_id = ANY($1)
		   OR target_id IN (SELECT post_id FROM posts WHERE author_id = ANY($1))
	`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM dm_conversations WHERE user_low = ANY($1) OR user_high = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM groups WHERE creator_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM post_bookmarks WHERE user_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM post_likes WHERE user_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM post_reposts WHERE user_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM post_mentions WHERE mentioned_user_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM post_media WHERE owner_id = ANY($1)`, uids)

	_, _ = e.pool.Exec(ctx, `UPDATE posts SET reply_to_post_id = NULL, root_post_id = NULL, root_reply_id = NULL, quote_post_id = NULL WHERE author_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM posts WHERE author_id = ANY($1)`, uids)

	if len(tags) > 0 {
		_, _ = e.pool.Exec(ctx, `DELETE FROM hashtags WHERE normalized_name = ANY($1) AND post_count = 0`, tags)
	}

	_, _ = e.pool.Exec(ctx, `DELETE FROM follows WHERE follower_id = ANY($1) OR following_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM user_blocks WHERE blocker_id = ANY($1) OR blocked_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM user_mutes WHERE muter_id = ANY($1) OR muted_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = ANY($1)`, uids)
	_, _ = e.pool.Exec(ctx, `DELETE FROM users WHERE user_id = ANY($1)`, uids)
}

// ---------- 1. Post Lifecycle, Mongolian Normalization, Unavailable Media & Concurrent Idempotency ----------

func TestIntegration_PostLifecycle_Mongolian_And_Idempotency(t *testing.T) {
	env := openTestEnv(t)
	ctx := context.Background()

	alice := env.createUser("alice", "ᠠᠯᠢᠰ")
	bob := env.createUser("bob", "ᠪᠣᠪ")
	bobUsername := env.usernameOf(bob)

	tagSuffix := strings.ReplaceAll(uuid.NewString()[:6], "-", "")
	tagWithFVS := "ᠮᠣᠩᠭᠣᠯ" + tagSuffix + "\u180B"
	tagNorm := "ᠮᠣᠩᠭᠣᠯ" + tagSuffix
	env.trackHashtag(tagNorm)

	nomioTitle := "Nomio_" + tagSuffix + "_Title"
	idemKey := "idem-" + uuid.NewString()
	imgID := uuid.New()

	// 5 concurrent Create calls sharing one Idempotency-Key must produce exactly 1 post without 23505.
	const workers = 5
	var (
		wg          sync.WaitGroup
		createdCnt  atomic.Int32
		returnedIDs = make(chan uuid.UUID, workers)
		errs        = make(chan error, workers)
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, created, err := env.postSvc.Create(ctx, alice, post.CreateInput{
				Content: fmt.Sprintf("ᠤᠯᠤᠰ\u202Fᠤᠨ #%s @%s", tagWithFVS, bobUsername),
				Media:   []post.MediaInput{{FileID: imgID, AltText: "alt_" + tagSuffix}},
				ExternalRef: &post.ExternalRef{
					SourceApp:       "nomio",
					SourceContentID: "art-" + tagSuffix,
					SourceURL:       "https://nomio.amjil.net/articles/" + tagSuffix,
					Title:           nomioTitle,
					Excerpt:         "excerpt_" + tagSuffix,
				},
				IdempotencyKey: idemKey,
			})
			if err != nil {
				errs <- err
				return
			}
			if created {
				createdCnt.Add(1)
			}
			returnedIDs <- p.PostID
		}()
	}
	wg.Wait()
	close(errs)
	close(returnedIDs)

	for err := range errs {
		t.Fatalf("concurrent idempotent Create failed: %v", err)
	}
	if got := createdCnt.Load(); got != 1 {
		t.Fatalf("expected exactly 1 creation under concurrent Idempotency-Key, got %d", got)
	}
	var postID uuid.UUID
	for id := range returnedIDs {
		if postID == uuid.Nil {
			postID = id
		} else if id != postID {
			t.Fatalf("idempotent calls returned divergent post IDs: %s vs %s", postID, id)
		}
	}

	// Normalized hashtag lookup without FVS must match.
	tagMeta, err := env.postSvc.GetHashtag(ctx, tagNorm)
	if err != nil || tagMeta.PostCount != 1 {
		t.Fatalf("GetHashtag(%s): meta=%+v err=%v", tagNorm, tagMeta, err)
	}

	// Outbox events: post.created, social.mentioned, notification.dispatch.
	if n := env.countOutboxBySubjectAndNeedle(events.SubjectPostCreated, postID.String()); n != 1 {
		t.Fatalf("expected 1 post.created outbox row, got %d", n)
	}
	if n := env.countOutboxBySubjectAndNeedle(events.SubjectSocialMentioned, postID.String()); n != 1 {
		t.Fatalf("expected 1 social.mentioned outbox row, got %d", n)
	}
	if n := env.countOutboxBySubjectAndNeedle(events.SubjectNotificationDispatch, "zuno:mention:"+postID.String()); n != 1 {
		t.Fatalf("expected 1 mention notification outbox row, got %d", n)
	}

	// Simulate mgl-storage object deletion consumer marking metadata.unavailable = true.
	if _, err := env.pool.Exec(ctx, `
		UPDATE post_media
		SET metadata = COALESCE(metadata, '{}'::jsonb) || '{"unavailable":true}'::jsonb
		WHERE post_id = $1
	`, postID); err != nil {
		t.Fatalf("mark media unavailable: %v", err)
	}
	gotUnavail, err := env.postSvc.Get(ctx, &alice, postID)
	if err != nil || len(gotUnavail.Media) != 1 || !gotUnavail.Media[0].Unavailable || gotUnavail.Media[0].URL != "" {
		t.Fatalf("expected degraded unavailable media with empty URL, got %+v err=%v", gotUnavail, err)
	}

	// Update post text and verify external_ref title stays indexed in search_text.
	newContent := "updated_body_" + tagSuffix + " #" + tagNorm
	updated, err := env.postSvc.Update(ctx, alice, postID, post.UpdateInput{Content: &newContent})
	if err != nil || updated.ExternalRef == nil || updated.ExternalRef.Title != nomioTitle {
		t.Fatalf("Update failed or lost external_ref: post=%+v err=%v", updated, err)
	}
	searchRes, err := env.postSvc.SearchPostsFiltered(ctx, &alice, post.SearchPostsFilter{
		Query: strings.ToLower(nomioTitle),
	})
	if err != nil || len(searchRes.Items) != 1 || searchRes.Items[0].PostID != postID {
		t.Fatalf("expected external_ref title searchable after Update, got res=%+v err=%v", searchRes, err)
	}

	// Soft-delete post and verify counters + hashtag post_count + post.deleted outbox event.
	if err := env.postSvc.Delete(ctx, alice, postID); err != nil {
		t.Fatalf("Delete post: %v", err)
	}
	aliceProf, err := env.userSvc.GetMe(ctx, alice)
	if err != nil || aliceProf.PostCount != 0 {
		t.Fatalf("expected alice post_count=0 after delete, got %+v err=%v", aliceProf, err)
	}
	tagAfter, err := env.postSvc.GetHashtag(ctx, tagNorm)
	if err != nil || tagAfter.PostCount != 0 {
		t.Fatalf("expected hashtag post_count=0 after delete, got %+v err=%v", tagAfter, err)
	}
	if n := env.countOutboxBySubjectAndNeedle(events.SubjectPostDeleted, postID.String()); n != 1 {
		t.Fatalf("expected 1 post.deleted outbox row, got %d", n)
	}
}

// ---------- 2. Social Graph, Visibility, Bookmarks, Mute, Block, Popular Explore & Advanced Search ----------

func TestIntegration_SocialGraph_Feeds_Mute_Block_Bookmarks(t *testing.T) {
	env := openTestEnv(t)
	ctx := context.Background()

	alice := env.createUser("alice_sg", "Alice")
	bob := env.createUser("bob_sg", "Bob")
	carol := env.createUser("carol_sg", "Carol")

	uniqueWord := "zunoit" + strings.ReplaceAll(uuid.NewString()[:6], "-", "")
	imgID := uuid.New()

	followersPost, _, err := env.postSvc.Create(ctx, alice, post.CreateInput{
		Content:    "secret " + uniqueWord,
		Visibility: "followers",
		Media:      []post.MediaInput{{FileID: imgID}},
	})
	if err != nil {
		t.Fatalf("Create followers post: %v", err)
	}
	publicPost, _, err := env.postSvc.Create(ctx, alice, post.CreateInput{
		Content:    "public ᠤᠯᠤᠰ\u202Fᠤᠨ " + uniqueWord,
		Visibility: "public",
		Media:      []post.MediaInput{{FileID: uuid.New()}},
	})
	if err != nil {
		t.Fatalf("Create public post: %v", err)
	}
	zeroScorePost, _, err := env.postSvc.Create(ctx, carol, post.CreateInput{
		Content:    "newer zero score " + uniqueWord,
		Visibility: "public",
	})
	if err != nil {
		t.Fatalf("Create carol post: %v", err)
	}

	// Non-follower cannot see followers-only post.
	if _, err := env.postSvc.Get(ctx, &bob, followersPost.PostID); !errors.Is(err, post.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for non-follower viewing followers post, got %v", err)
	}

	// Follow -> followers-only post becomes readable with signed ?grant= image URL.
	if created, err := env.socialSvc.Follow(ctx, bob, alice); err != nil || !created {
		t.Fatalf("Follow bob->alice: created=%v err=%v", created, err)
	}
	gotFollowersPost, err := env.postSvc.Get(ctx, &bob, followersPost.PostID)
	if err != nil || len(gotFollowersPost.Media) != 1 || !strings.Contains(gotFollowersPost.Media[0].URL, "?grant=") {
		t.Fatalf("expected signed grant URL for followers-only media, got %+v err=%v", gotFollowersPost, err)
	}

	// Like, repost, reply, quote, and bookmark.
	if cnt, err := env.postSvc.Like(ctx, bob, publicPost.PostID); err != nil || cnt != 1 {
		t.Fatalf("Like: cnt=%d err=%v", cnt, err)
	}
	if cnt, err := env.postSvc.Repost(ctx, bob, publicPost.PostID); err != nil || cnt != 1 {
		t.Fatalf("Repost: cnt=%d err=%v", cnt, err)
	}
	if _, _, err := env.postSvc.Create(ctx, bob, post.CreateInput{
		Content:       "reply " + uniqueWord,
		ReplyToPostID: &publicPost.PostID,
	}); err != nil {
		t.Fatalf("Create reply: %v", err)
	}
	quotePost, _, err := env.postSvc.Create(ctx, bob, post.CreateInput{
		Content:     "quote " + uniqueWord,
		QuotePostID: &publicPost.PostID,
	})
	if err != nil || quotePost.QuotePost == nil || quotePost.QuotePost.PostID != publicPost.PostID {
		t.Fatalf("Quote post: quote=%+v err=%v", quotePost, err)
	}
	if err := env.postSvc.Bookmark(ctx, bob, publicPost.PostID); err != nil {
		t.Fatalf("Bookmark: %v", err)
	}
	bms, err := env.postSvc.ListBookmarks(ctx, bob, 20, "")
	if err != nil || len(bms.Items) != 1 || bms.Items[0].PostID != publicPost.PostID || !bms.Items[0].IsBookmarked {
		t.Fatalf("ListBookmarks: %+v err=%v", bms, err)
	}

	// Popular explore 2-page cursor pagination must be stable and disjoint.
	page1, err := env.postSvc.ExploreFeedSorted(ctx, &carol, "popular", "7d", 1, "")
	if err != nil || len(page1.Items) != 1 || !page1.HasMore || page1.NextCursor == "" {
		t.Fatalf("ExploreFeedSorted page1: %+v err=%v", page1, err)
	}
	page2, err := env.postSvc.ExploreFeedSorted(ctx, &carol, "popular", "7d", 1, page1.NextCursor)
	if err != nil || len(page2.Items) != 1 || page2.Items[0].PostID == page1.Items[0].PostID {
		t.Fatalf("ExploreFeedSorted page2 overlapped or failed: p1=%s p2=%+v err=%v", page1.Items[0].PostID, page2, err)
	}
	// Verify score ordering across our two posts when both appear in window.
	popAll, err := env.postSvc.ExploreFeedSorted(ctx, &carol, "popular", "7d", 50, "")
	if err != nil {
		t.Fatalf("ExploreFeedSorted popular: %v", err)
	}
	idxAlice, idxCarol := -1, -1
	for i, item := range popAll.Items {
		if item.PostID == publicPost.PostID {
			idxAlice = i
		}
		if item.PostID == zeroScorePost.PostID {
			idxCarol = i
		}
	}
	if idxAlice >= 0 && idxCarol >= 0 && idxAlice >= idxCarol {
		t.Fatalf("expected engaged post (%d) ranked ahead of zero-score post (%d)", idxAlice, idxCarol)
	}

	// Advanced search: author + has_media + time window + normalized Mongolian NNBSP->space.
	aliceUsername := env.usernameOf(alice)
	after := time.Now().UTC().Add(-10 * time.Minute)
	before := time.Now().UTC().Add(10 * time.Minute)
	advRes, err := env.postSvc.SearchPostsFiltered(ctx, &bob, post.SearchPostsFilter{
		Query:    "ᠤᠯᠤᠰ ᠤᠨ " + uniqueWord,
		Author:   aliceUsername,
		HasMedia: true,
		After:    &after,
		Before:   &before,
	})
	if err != nil || len(advRes.Items) != 1 || advRes.Items[0].PostID != publicPost.PostID {
		t.Fatalf("SearchPostsFiltered: res=%+v err=%v", advRes, err)
	}

	// Mute hides Alice from Bob's feeds & search while preserving follow.
	if err := env.socialSvc.Mute(ctx, bob, alice); err != nil {
		t.Fatalf("Mute: %v", err)
	}
	aliceViewByBob, err := env.userSvc.GetByID(ctx, &bob, alice)
	if err != nil || !aliceViewByBob.IsFollowing || !aliceViewByBob.IsMuted {
		t.Fatalf("expected IsFollowing=true and IsMuted=true, got %+v err=%v", aliceViewByBob, err)
	}
	feedAfterMute, err := env.postSvc.FollowingFeed(ctx, bob, 20, "")
	if err != nil {
		t.Fatalf("FollowingFeed after mute: %v", err)
	}
	for _, p := range feedAfterMute.Items {
		if p.AuthorID == alice {
			t.Fatalf("muted author's post leaked into FollowingFeed: %s", p.PostID)
		}
	}
	if err := env.socialSvc.Unmute(ctx, bob, alice); err != nil {
		t.Fatalf("Unmute: %v", err)
	}

	// Mutual follow -> Block severs both follows and degrades quoted post to QuoteUnavailable.
	if _, err := env.socialSvc.Follow(ctx, alice, bob); err != nil {
		t.Fatalf("Follow alice->bob: %v", err)
	}
	if err := env.socialSvc.Block(ctx, bob, alice); err != nil {
		t.Fatalf("Block bob->alice: %v", err)
	}
	aliceAfterBlock, err := env.userSvc.GetByID(ctx, &bob, alice)
	if err != nil || aliceAfterBlock.IsFollowing || aliceAfterBlock.IsFollowedBy || !aliceAfterBlock.IsBlocked {
		t.Fatalf("expected severed follows & IsBlocked=true, got %+v err=%v", aliceAfterBlock, err)
	}
	if _, err := env.socialSvc.Follow(ctx, alice, bob); !errors.Is(err, social.ErrForbidden) {
		t.Fatalf("blocked user must not follow blocker, got %v", err)
	}
	quoteAfterBlock, err := env.postSvc.Get(ctx, &bob, quotePost.PostID)
	if err != nil || !quoteAfterBlock.QuoteUnavailable || quoteAfterBlock.QuotePost != nil {
		t.Fatalf("expected QuoteUnavailable=true after block, got %+v err=%v", quoteAfterBlock, err)
	}

	// SuggestUsers must exclude self and blocked users.
	suggested, err := env.userSvc.SuggestUsers(ctx, &bob, 20)
	if err != nil {
		t.Fatalf("SuggestUsers: %v", err)
	}
	for _, u := range suggested {
		if u.UserID == bob || u.UserID == alice {
			t.Fatalf("SuggestUsers leaked self or blocked user: %+v", u)
		}
	}
}

// ---------- 3. Moderation Reports: hide_post & disable_user ----------

func TestIntegration_Moderation_Reports_HidePost_And_DisableUser(t *testing.T) {
	env := openTestEnv(t)
	ctx := context.Background()

	reporter := env.createUser("rep", "Reporter")
	offender := env.createUser("off", "Offender")

	tagNorm := "modtag" + strings.ReplaceAll(uuid.NewString()[:6], "-", "")
	env.trackHashtag(tagNorm)

	badPost, _, err := env.postSvc.Create(ctx, offender, post.CreateInput{
		Content: "spam content #" + tagNorm,
	})
	if err != nil {
		t.Fatalf("Create offender post: %v", err)
	}

	repPost, err := env.socialSvc.CreateReport(ctx, reporter, social.CreateReportInput{
		TargetType:  "post",
		TargetID:    badPost.PostID,
		Reason:      "spam",
		Description: "automated spam",
	})
	if err != nil {
		t.Fatalf("CreateReport post: %v", err)
	}

	listRes, err := env.socialSvc.ListReports(ctx, "pending", 50, "")
	if err != nil {
		t.Fatalf("ListReports: %v", err)
	}
	var found bool
	for _, r := range listRes.Items {
		if r.ReportID == repPost.ReportID {
			found = true
			if !strings.Contains(r.TargetPreview, "spam content") || r.ReporterUsername == "" {
				t.Fatalf("expected hydrated preview & reporter username, got %+v", r)
			}
		}
	}
	if !found {
		t.Fatalf("report %s missing from ListReports", repPost.ReportID)
	}

	// hide_post: soft-deletes post, decrements counters, emits post.deleted outbox event.
	if _, err := env.socialSvc.ResolveReport(ctx, repPost.ReportID, social.ResolveReportInput{
		Status: "resolved",
		Action: "hide_post",
	}); err != nil {
		t.Fatalf("ResolveReport hide_post: %v", err)
	}
	if _, err := env.postSvc.Get(ctx, &reporter, badPost.PostID); !errors.Is(err, post.ErrNotFound) {
		t.Fatalf("hidden post should return ErrNotFound, got %v", err)
	}
	offProf, err := env.userSvc.GetMe(ctx, offender)
	if err != nil || offProf.PostCount != 0 {
		t.Fatalf("expected offender post_count=0 after hide_post, got %+v err=%v", offProf, err)
	}
	tagAfter, err := env.postSvc.GetHashtag(ctx, tagNorm)
	if err != nil || tagAfter.PostCount != 0 {
		t.Fatalf("expected hashtag post_count=0 after hide_post, got %+v err=%v", tagAfter, err)
	}
	if n := env.countOutboxBySubjectAndNeedle(events.SubjectPostDeleted, badPost.PostID.String()); n != 1 {
		t.Fatalf("expected post.deleted outbox event on hide_post, got %d", n)
	}

	// Seed active auth_session, then resolve user report with disable_user.
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO auth_sessions (session_hash, user_id, access_token_enc, access_expires_at, session_expires_at)
		VALUES ($1, $2, 'enc', NOW() + INTERVAL '1 hour', NOW() + INTERVAL '1 day')
	`, "sess_"+strings.ReplaceAll(uuid.NewString(), "-", ""), offender); err != nil {
		t.Fatalf("seed auth_session: %v", err)
	}

	repUser, err := env.socialSvc.CreateReport(ctx, reporter, social.CreateReportInput{
		TargetType: "user",
		TargetID:   offender,
		Reason:     "harassment",
	})
	if err != nil {
		t.Fatalf("CreateReport user: %v", err)
	}
	if _, err := env.socialSvc.ResolveReport(ctx, repUser.ReportID, social.ResolveReportInput{
		Status: "resolved",
		Action: "disable_user",
	}); err != nil {
		t.Fatalf("ResolveReport disable_user: %v", err)
	}

	var status string
	var sessCount int
	_ = env.pool.QueryRow(ctx, `SELECT status FROM users WHERE user_id = $1`, offender).Scan(&status)
	_ = env.pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM auth_sessions WHERE user_id = $1`, offender).Scan(&sessCount)
	if status != "disabled" || sessCount != 0 || env.invalidator.Count(offender) != 1 {
		t.Fatalf("disable_user did not fully revoke user: status=%s sessCount=%d invalidations=%d",
			status, sessCount, env.invalidator.Count(offender))
	}
}

// ---------- 4. Messaging Authz: Private Account DM Policy & Block Anti-Bypass ----------

func TestIntegration_MessagingAuthz_DM_Policy_And_BlockBypass(t *testing.T) {
	env := openTestEnv(t)
	ctx := context.Background()

	alice := env.createUser("alice_dm", "AliceDM")
	bob := env.createUser("bob_dm", "BobDM")
	innocent := env.createUser("carol_dm", "CarolDM")
	convID := uuid.New()

	isPriv := true
	if _, err := env.userSvc.UpdateMe(ctx, bob, user.UpdateProfileInput{IsPrivate: &isPriv}); err != nil {
		t.Fatalf("set bob private: %v", err)
	}

	mockMsg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/conversations/" + convID.String():
			_ = json.NewEncoder(w).Encode(map[string]any{"conversation_type": "direct"})
		case "/api/v1/conversations/" + convID.String() + "/members":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"user_id": alice}, {"user_id": bob}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockMsg.Close()

	authzSvc := messagingauthz.NewService(env.pool, mockMsg.URL, "test-zuno-dm-secret-32bytes", 5*time.Minute)

	// Private account Bob does not follow Alice -> direct.create rejected.
	if _, err := authzSvc.Mint(ctx, alice, "tok-alice", messagingauthz.MintInput{
		Action:       "direct.create",
		TargetUserID: &bob,
	}); !errors.Is(err, messagingauthz.ErrForbidden) {
		t.Fatalf("expected ErrForbidden messaging private user who doesn't follow actor, got %v", err)
	}

	// Bob follows Alice -> direct.create & direct.send allowed (caches dm_conversations).
	if _, err := env.socialSvc.Follow(ctx, bob, alice); err != nil {
		t.Fatalf("Follow bob->alice: %v", err)
	}
	if res, err := authzSvc.Mint(ctx, alice, "tok-alice", messagingauthz.MintInput{
		Action:       "direct.create",
		TargetUserID: &bob,
	}); err != nil || res.Token == "" {
		t.Fatalf("expected direct.create allowed, got res=%+v err=%v", res, err)
	}
	if res, err := authzSvc.Mint(ctx, alice, "tok-alice", messagingauthz.MintInput{
		Action:         "direct.send",
		ConversationID: &convID,
	}); err != nil || res.Token == "" {
		t.Fatalf("expected direct.send allowed, got res=%+v err=%v", res, err)
	}

	// Bob blocks Alice -> omitting or spoofing TargetUserID must still be rejected.
	if err := env.socialSvc.Block(ctx, bob, alice); err != nil {
		t.Fatalf("Block bob->alice: %v", err)
	}
	if _, err := authzSvc.Mint(ctx, alice, "tok-alice", messagingauthz.MintInput{
		Action:         "direct.send",
		ConversationID: &convID,
	}); !errors.Is(err, messagingauthz.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on omitted TargetUserID after block, got %v", err)
	}
	if _, err := authzSvc.Mint(ctx, alice, "tok-alice", messagingauthz.MintInput{
		Action:         "direct.send",
		ConversationID: &convID,
		TargetUserID:   &innocent,
	}); !errors.Is(err, messagingauthz.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when spoofing innocent TargetUserID, got %v", err)
	}
}

// ---------- 5. Group Quotas, Concurrency, Stale Self-Heal & Dissolve Anti-Bypass ----------

type mockGroupState struct {
	mu      sync.Mutex
	members map[uuid.UUID]map[uuid.UUID]string // convID -> userID -> role
}

func newMockGroupMessagingServer(t *testing.T, state *mockGroupState) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/conversations/groups":
			if r.Header.Get("X-App-Authz") == "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			var req struct {
				Title     string      `json:"title"`
				MemberIDs []uuid.UUID `json:"member_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			actorID, _ := uuid.Parse(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			convID := uuid.New()

			state.mu.Lock()
			m := map[uuid.UUID]string{actorID: "owner"}
			for _, id := range req.MemberIDs {
				if id != actorID {
					m[id] = "member"
				}
			}
			state.members[convID] = m
			state.mu.Unlock()

			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"conversation_id": convID})

		case strings.HasPrefix(r.URL.Path, "/api/v1/conversations/") && strings.HasSuffix(r.URL.Path, "/members"):
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/conversations/"), "/")
			convID, err := uuid.Parse(parts[0])
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			state.mu.Lock()
			defer state.mu.Unlock()
			m, ok := state.members[convID]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if r.Method == http.MethodGet {
				items := make([]map[string]any, 0, len(m))
				for uid, role := range m {
					items = append(items, map[string]any{"user_id": uid, "member_role": role})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
				return
			}

		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/members/"):
			trimmed := strings.TrimPrefix(r.URL.Path, "/api/v1/conversations/")
			segs := strings.Split(trimmed, "/")
			convID, _ := uuid.Parse(segs[0])
			targetID, _ := uuid.Parse(segs[2])

			state.mu.Lock()
			defer state.mu.Unlock()
			m, ok := state.members[convID]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if m[targetID] == "owner" && len(m) > 1 {
				w.WriteHeader(http.StatusConflict)
				return
			}
			delete(m, targetID)
			w.WriteHeader(http.StatusNoContent)

		default:
			http.NotFound(w, r)
		}
	}))
}

func TestIntegration_GroupQuota_Concurrency_And_DissolveAntiBypass(t *testing.T) {
	env := openTestEnv(t)
	ctx := context.Background()

	creator := env.createUser("grp_owner", "Owner")
	member1 := env.createUser("grp_m1", "Member1")
	blockedUser := env.createUser("grp_blk", "Blocked")

	if err := env.socialSvc.Block(ctx, creator, blockedUser); err != nil {
		t.Fatalf("Block blockedUser: %v", err)
	}

	// Seed an abandoned 'creating' row older than 5 minutes to verify self-healing.
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO groups (group_id, creator_id, title, status, created_at)
		VALUES ($1, $2, 'stale', 'creating', NOW() - INTERVAL '10 minutes')
	`, uuid.New(), creator); err != nil {
		t.Fatalf("seed stale creating group: %v", err)
	}

	state := &mockGroupState{members: make(map[uuid.UUID]map[uuid.UUID]string)}
	mockMsg := newMockGroupMessagingServer(t, state)
	defer mockMsg.Close()

	authzSvc := messagingauthz.NewService(env.pool, mockMsg.URL, "test-zuno-group-secret-32bytes", 5*time.Minute)
	groupSvc := group.NewService(env.pool, mockMsg.URL, authzSvc, 2, 3)

	// Stale creating row must not consume quota.
	q0, err := groupSvc.GetQuota(ctx, creator)
	if err != nil || q0.Used != 0 || q0.Remaining != 2 || !q0.CanCreate {
		t.Fatalf("expected 0/2 quota ignoring stale creating row, got %+v err=%v", q0, err)
	}

	// Inviting a blocked user must be rejected before consuming quota.
	if _, err := groupSvc.Create(ctx, creator, creator.String(), group.CreateInput{
		Title:     "Blocked Invite",
		MemberIDs: []uuid.UUID{blockedUser},
	}); !errors.Is(err, group.ErrForbidden) {
		t.Fatalf("expected ErrForbidden inviting blocked user, got %v", err)
	}

	// Fire 5 concurrent Create calls with MAX_GROUPS_PER_USER=2 -> exactly 2 succeed.
	const burst = 5
	var (
		wg        sync.WaitGroup
		okGroups  = make(chan *group.Group, burst)
		quotaErrs atomic.Int32
		otherErrs = make(chan error, burst)
	)
	for i := 0; i < burst; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			g, err := groupSvc.Create(ctx, creator, creator.String(), group.CreateInput{
				Title:     fmt.Sprintf("Group %d", idx),
				MemberIDs: []uuid.UUID{member1},
			})
			if err != nil {
				if errors.Is(err, group.ErrQuotaExceeded) {
					quotaErrs.Add(1)
				} else {
					otherErrs <- err
				}
				return
			}
			okGroups <- g
		}(i)
	}
	wg.Wait()
	close(okGroups)
	close(otherErrs)

	for err := range otherErrs {
		t.Fatalf("unexpected non-quota error during concurrent group Create: %v", err)
	}
	var created []*group.Group
	for g := range okGroups {
		created = append(created, g)
	}
	if len(created) != 2 || quotaErrs.Load() != 3 {
		t.Fatalf("expected 2 created and 3 ErrQuotaExceeded, got created=%d quotaErrs=%d", len(created), quotaErrs.Load())
	}

	g1 := created[0]

	// Dissolve must fail while member1 is still in the group.
	if err := groupSvc.Dissolve(ctx, creator, g1.ConversationID, creator.String()); !errors.Is(err, group.ErrGroupNotEmpty) {
		t.Fatalf("expected ErrGroupNotEmpty while members remain, got %v", err)
	}

	// Simulate ownership transfer (creator -> admin, member1 -> owner):
	// creator must NOT be able to dissolve and reclaim quota!
	state.mu.Lock()
	state.members[g1.ConversationID] = map[uuid.UUID]string{
		creator: "admin",
		member1: "owner",
	}
	state.mu.Unlock()
	if err := groupSvc.Dissolve(ctx, creator, g1.ConversationID, creator.String()); !errors.Is(err, group.ErrGroupNotEmpty) {
		t.Fatalf("expected ErrGroupNotEmpty after ownership transfer, got %v", err)
	}

	// Restore sole owner -> Dissolve succeeds and frees 1 quota slot (2/2 -> 1/2).
	state.mu.Lock()
	state.members[g1.ConversationID] = map[uuid.UUID]string{creator: "owner"}
	state.mu.Unlock()
	if err := groupSvc.Dissolve(ctx, creator, g1.ConversationID, creator.String()); err != nil {
		t.Fatalf("sole owner Dissolve failed: %v", err)
	}

	qAfter, err := groupSvc.GetQuota(ctx, creator)
	if err != nil || qAfter.Used != 1 || qAfter.Remaining != 1 || !qAfter.CanCreate {
		t.Fatalf("expected 1/2 quota after Dissolve, got %+v err=%v", qAfter, err)
	}

	if _, err := groupSvc.Create(ctx, creator, creator.String(), group.CreateInput{Title: "Replacement"}); err != nil {
		t.Fatalf("replacement group Create after Dissolve failed: %v", err)
	}
}
