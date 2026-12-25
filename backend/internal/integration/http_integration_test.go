package integration_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"mgl-zuno-app/internal/auth"
	"mgl-zuno-app/internal/group"
	"mgl-zuno-app/internal/httpapi"
	"mgl-zuno-app/internal/messagingauthz"
)

type apiEnvelope struct {
	Data       json.RawMessage `json:"data"`
	Pagination *struct {
		NextCursor string `json:"next_cursor"`
		HasMore    bool   `json:"has_more"`
	} `json:"pagination"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func TestIntegration_HTTP_EndToEnd_Router_And_Auth(t *testing.T) {
	env := openTestEnv(t)

	alice := env.createUser("http_alice", "HTTP Alice")
	bob := env.createUser("http_bob", "HTTP Bob")
	admin := env.createUser("http_admin", "HTTP Admin")

	// Mock mgl-id /oauth/introspect mapping bearer tokens (user UUIDs) to active principals.
	rolesByToken := map[string]string{
		alice.String(): "user",
		bob.String():   "user",
		admin.String(): "admin",
	}
	mockID := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/introspect" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		tok := r.FormValue("token")
		role, ok := rolesByToken[tok]
		if !ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"active": false})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"active": true,
			"sub":    tok,
			"role":   role,
			"exp":    time.Now().Add(10 * time.Minute).Unix(),
		})
	}))
	defer mockID.Close()

	state := &mockGroupState{members: make(map[uuid.UUID]map[uuid.UUID]string)}
	mockMsg := newMockGroupMessagingServer(t, state)
	defer mockMsg.Close()

	verifier := auth.NewVerifier(mockID.URL, "zuno-test", "secret", 30*time.Second, nil)
	oauthH := auth.NewOAuthHandler(env.pool, auth.OAuthConfig{
		SessionSecret: "test-session-secret-at-least-32-chars",
	})
	authzSvc := messagingauthz.NewService(env.pool, mockMsg.URL, "test-http-secret-32bytes", 5*time.Minute)
	groupSvc := group.NewService(env.pool, mockMsg.URL, authzSvc, 1, 10)

	router := httpapi.NewRouter(
		env.pool,
		oauthH,
		verifier,
		env.userSvc,
		env.socialSvc,
		env.postSvc,
		authzSvc,
		groupSvc,
		nil,
		[]string{"http://127.0.0.1:5174"},
	)

	doReq := func(method, target, token string, body any, extraHeaders map[string]string) (int, apiEnvelope) {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatalf("encode body: %v", err)
			}
		}
		req := httptest.NewRequest(method, target, &buf)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		var out apiEnvelope
		if rec.Body.Len() > 0 {
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("%s %s: decode response (%d %q): %v", method, target, rec.Code, rec.Body.String(), err)
			}
		}
		return rec.Code, out
	}

	// 1. Health & Ready
	if code, envResp := doReq(http.MethodGet, "/ready", "", nil, nil); code != http.StatusOK || envResp.Error != nil {
		t.Fatalf("GET /ready: code=%d resp=%+v", code, envResp)
	}

	// 2. Unauthenticated write rejected with 401
	if code, envResp := doReq(http.MethodPost, "/api/v1/posts", "", map[string]any{"content": "hi"}, nil); code != http.StatusUnauthorized || envResp.Error == nil {
		t.Fatalf("expected 401 unauthenticated POST /posts, got %d %+v", code, envResp)
	}

	// 3. Create post with Idempotency-Key (201 first time, 200 on replay)
	idemKey := "http-idem-" + uuid.NewString()
	uniqueTok := "httpit" + strings.ReplaceAll(uuid.NewString()[:6], "-", "")
	code1, resp1 := doReq(http.MethodPost, "/api/v1/posts", alice.String(), map[string]any{
		"content": "hello " + uniqueTok,
		"media":   []map[string]any{{"file_id": uuid.New()}},
	}, map[string]string{"Idempotency-Key": idemKey})
	if code1 != http.StatusCreated {
		t.Fatalf("expected 201 on first POST /posts, got %d %+v", code1, resp1)
	}
	var createdPost struct {
		PostID string `json:"post_id"`
	}
	_ = json.Unmarshal(resp1.Data, &createdPost)

	code2, resp2 := doReq(http.MethodPost, "/api/v1/posts", alice.String(), map[string]any{
		"content": "hello " + uniqueTok,
	}, map[string]string{"Idempotency-Key": idemKey})
	if code2 != http.StatusOK {
		t.Fatalf("expected 200 on idempotent replay, got %d %+v", code2, resp2)
	}
	var replayPost struct {
		PostID string `json:"post_id"`
	}
	_ = json.Unmarshal(resp2.Data, &replayPost)
	if replayPost.PostID != createdPost.PostID {
		t.Fatalf("idempotent replay returned different post_id: %s vs %s", createdPost.PostID, replayPost.PostID)
	}

	// 4. PATCH /posts/{id}: Bob gets 403, Alice gets 200
	if code, _ := doReq(http.MethodPatch, "/api/v1/posts/"+createdPost.PostID, bob.String(), map[string]any{"content": "hack"}, nil); code != http.StatusForbidden {
		t.Fatalf("expected 403 when non-author patches post, got %d", code)
	}
	if code, _ := doReq(http.MethodPatch, "/api/v1/posts/"+createdPost.PostID, alice.String(), map[string]any{"content": "edited " + uniqueTok}, nil); code != http.StatusOK {
		t.Fatalf("expected 200 when author patches post, got %d", code)
	}

	// 5. Bookmarks round-trip
	if code, _ := doReq(http.MethodPost, "/api/v1/posts/"+createdPost.PostID+"/bookmark", bob.String(), nil, nil); code != http.StatusOK {
		t.Fatalf("POST bookmark failed: %d", code)
	}
	codeBm, respBm := doReq(http.MethodGet, "/api/v1/bookmarks", bob.String(), nil, nil)
	if codeBm != http.StatusOK || !strings.Contains(string(respBm.Data), createdPost.PostID) {
		t.Fatalf("GET /bookmarks missing post: code=%d data=%s", codeBm, string(respBm.Data))
	}

	// 6. Static vs param route precedence: /users/suggested, /users/me/mutes, /hashtags/trending
	if code, _ := doReq(http.MethodGet, "/api/v1/users/suggested?limit=5", bob.String(), nil, nil); code != http.StatusOK {
		t.Fatalf("GET /users/suggested failed (route conflict?): %d", code)
	}
	if code, _ := doReq(http.MethodPost, "/api/v1/users/"+alice.String()+"/mute", bob.String(), nil, nil); code != http.StatusOK {
		t.Fatalf("POST mute failed: %d", code)
	}
	if code, respMute := doReq(http.MethodGet, "/api/v1/users/me/mutes", bob.String(), nil, nil); code != http.StatusOK || !strings.Contains(string(respMute.Data), alice.String()) {
		t.Fatalf("GET /users/me/mutes failed: code=%d data=%s", code, string(respMute.Data))
	}
	if code, _ := doReq(http.MethodDelete, "/api/v1/users/"+alice.String()+"/mute", bob.String(), nil, nil); code != http.StatusOK {
		t.Fatalf("DELETE mute failed: %d", code)
	}

	// 7. Popular explore & advanced search validation
	if code, _ := doReq(http.MethodGet, "/api/v1/feeds/explore?sort=popular&window=7d", "", nil, nil); code != http.StatusOK {
		t.Fatalf("GET /feeds/explore?sort=popular&window=7d failed: %d", code)
	}
	if code, _ := doReq(http.MethodGet, "/api/v1/feeds/explore?sort=popular&window=99d", "", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid explore window, got %d", code)
	}
	searchURL := fmt.Sprintf("/api/v1/search/posts?q=%s&author=%s&has_media=true",
		url.QueryEscape(uniqueTok), url.QueryEscape(env.usernameOf(alice)))
	if code, respS := doReq(http.MethodGet, searchURL, bob.String(), nil, nil); code != http.StatusOK || !strings.Contains(string(respS.Data), createdPost.PostID) {
		t.Fatalf("GET advanced search failed: code=%d data=%s", code, string(respS.Data))
	}
	if code, _ := doReq(http.MethodGet, "/api/v1/search/posts?q=abc&after=not-a-date", bob.String(), nil, nil); code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid after timestamp, got %d", code)
	}

	// 8. Admin moderation authorization (regular user 403, admin 200)
	if code, _ := doReq(http.MethodGet, "/api/v1/admin/reports", bob.String(), nil, nil); code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin GET /admin/reports, got %d", code)
	}
	codeRep, respRep := doReq(http.MethodPost, "/api/v1/reports", bob.String(), map[string]any{
		"target_type": "post",
		"target_id":   createdPost.PostID,
		"reason":      "spam",
	}, nil)
	if codeRep != http.StatusCreated {
		t.Fatalf("POST /reports failed: %d %+v", codeRep, respRep)
	}
	var rep struct {
		ReportID string `json:"report_id"`
	}
	_ = json.Unmarshal(respRep.Data, &rep)

	if code, _ := doReq(http.MethodGet, "/api/v1/admin/reports?status=pending", admin.String(), nil, nil); code != http.StatusOK {
		t.Fatalf("admin GET /admin/reports failed: %d", code)
	}
	if code, _ := doReq(http.MethodPatch, "/api/v1/admin/reports/"+rep.ReportID, admin.String(), map[string]any{
		"status": "resolved",
		"action": "hide_post",
	}, nil); code != http.StatusOK {
		t.Fatalf("admin PATCH /admin/reports hide_post failed: %d", code)
	}

	// 9. Group quota enforcement via HTTP (cap=1 -> 1st 201, 2nd 403 GROUP_QUOTA_EXCEEDED)
	if code, _ := doReq(http.MethodPost, "/api/v1/groups", alice.String(), map[string]any{"title": "G1"}, nil); code != http.StatusCreated {
		t.Fatalf("1st POST /groups failed: %d", code)
	}
	if code, respG2 := doReq(http.MethodPost, "/api/v1/groups", alice.String(), map[string]any{"title": "G2"}, nil); code != http.StatusForbidden || respG2.Error == nil || respG2.Error.Code != "GROUP_QUOTA_EXCEEDED" {
		t.Fatalf("expected 403 GROUP_QUOTA_EXCEEDED on 2nd group, got %d %+v", code, respG2)
	}
}
