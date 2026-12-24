package web

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/majimenezp/Karaokelist3/internal/catalog"
)

func TestRequestLimitReturns429(t *testing.T) {
	repo, _, _, _ := playerFixture(t)
	server := New(repo, nil, "", "token", WithMaxPendingRequests(2))
	defer server.Close()
	post := func() *httptest.ResponseRecorder {
		body := `{"trackId":1}`
		req := httptest.NewRequest(http.MethodPost, "/api/requests", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "karaoke_name", Value: "Singer"})
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		return w
	}
	// playerFixture already queued one request for "Singer".
	if w := post(); w.Code != http.StatusCreated {
		t.Fatalf("second request status = %d, body %q", w.Code, w.Body.String())
	}
	if w := post(); w.Code != http.StatusTooManyRequests {
		t.Fatalf("third request status = %d, want 429", w.Code)
	}
}

func TestMethodAndAuthGuards(t *testing.T) {
	repo, _, _, _ := playerFixture(t)
	server := New(repo, nil, "", "token")
	defer server.Close()
	cases := []struct {
		method, path, token string
		want                int
	}{
		{http.MethodGet, "/api/control", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/control", "", http.StatusUnauthorized},
		{http.MethodGet, "/api/requests", "", http.StatusUnauthorized},
		{http.MethodGet, "/api/requests", "token", http.StatusOK},
		{http.MethodDelete, "/api/greetings", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/admin/transition-delay", "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.token != "" {
			req.Header.Set("X-Admin-Token", tc.token)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%s %s token=%q: status %d, want %d", tc.method, tc.path, tc.token, w.Code, tc.want)
		}
	}
}

func TestStaticAssetsAreMinified(t *testing.T) {
	repo, _, _, _ := playerFixture(t)
	server := New(repo, nil, "", "token")
	defer server.Close()
	original, err := assets.ReadFile("static/player.js")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/player.js", nil))
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/javascript") {
		t.Fatalf("status %d type %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w.Body.Len() == 0 || w.Body.Len() >= len(original) {
		t.Fatalf("served %d bytes, original %d: not minified", w.Body.Len(), len(original))
	}
	w = httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/static/missing.js", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d", w.Code)
	}
}

func TestInternalErrorsAreLoggedNotExposed(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	repo, _, _, _ := playerFixture(t)
	server := New(repo, nil, "", "token")
	defer server.Close()
	_ = repo.Close()
	w := httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/greetings", nil))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "sql") {
		t.Fatalf("status %d body %q", w.Code, w.Body.String())
	}
	if !strings.Contains(buf.String(), "ERROR GET /api/greetings") {
		t.Fatalf("error not logged: %q", buf.String())
	}
}

func TestArtistsIndexIsFilteredByLetter(t *testing.T) {
	repo, _, _, _ := playerFixture(t)
	tracks := []catalog.Track{
		{Title: "t1", Artist: "Álvaro", CDGPath: "/1.cdg", MP3Path: "/1.mp3"},
		{Title: "t2", Artist: "Abba", CDGPath: "/2.cdg", MP3Path: "/2.mp3"},
		{Title: "t3", Artist: "Beto", CDGPath: "/3.cdg", MP3Path: "/3.mp3"},
		{Title: "t4", Artist: "50 Cent", CDGPath: "/4.cdg", MP3Path: "/4.mp3"},
		{Title: "t5", CDGPath: "/5.cdg", MP3Path: "/5.mp3"},
	}
	if err := repo.Refresh(context.Background(), tracks); err != nil {
		t.Fatal(err)
	}
	server := New(repo, nil, "", "token")
	defer server.Close()
	get := func(path string) string {
		w := httptest.NewRecorder()
		server.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s status %d", path, w.Code)
		}
		return w.Body.String()
	}
	body := get("/artists?letter=a")
	if !strings.Contains(body, "Abba") || !strings.Contains(body, "Álvaro") || strings.Contains(body, "Beto") {
		t.Fatalf("letter A page wrong: %s", body)
	}
	body = get("/artists?letter=%23")
	if !strings.Contains(body, "50 Cent") || !strings.Contains(body, "Sin artista") || strings.Contains(body, "Abba") {
		t.Fatalf("letter # page wrong")
	}
	if body = get("/artists"); !strings.Contains(body, "Abba") || strings.Contains(body, "Beto") {
		t.Fatalf("default page should show first letter only")
	}
}

func TestAnnouncementsAndQR(t *testing.T) {
	repo, _, _, _ := playerFixture(t)
	server := New(repo, nil, "", "token", WithListen(":8080"))
	defer server.Close()
	do := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			req.Header.Set("X-Admin-Token", "token")
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		return w
	}
	if w := do(http.MethodPost, "/api/admin/announcements", `{"message":"Hola","minutes":0}`, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", w.Code)
	}
	if w := do(http.MethodPost, "/api/admin/announcements", `{"message":"Hola","minutes":0}`, true); w.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body %q", w.Code, w.Body.String())
	}
	w := do(http.MethodGet, "/api/announcements", "", false)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"message":"Hola"`) || !strings.Contains(w.Body.String(), ":8080") {
		t.Fatalf("announcements = %d %s", w.Code, w.Body.String())
	}
	if w := do(http.MethodGet, "/api/qr.png", "", false); w.Code != http.StatusOK && w.Code != http.StatusNotFound {
		t.Fatalf("qr status = %d", w.Code)
	}
	if w := do(http.MethodDelete, "/api/admin/announcements?id=1", "", true); w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", w.Code)
	}
}

func TestAdminDeletesGreetings(t *testing.T) {
	repo, _, _, _ := playerFixture(t)
	server := New(repo, nil, "", "token")
	defer server.Close()
	item, err := repo.AddGreeting(context.Background(), "Ana", "feo")
	if err != nil {
		t.Fatal(err)
	}
	do := func(path string, auth bool) int {
		req := httptest.NewRequest(http.MethodDelete, path, nil)
		if auth {
			req.Header.Set("X-Admin-Token", "token")
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		return w.Code
	}
	path := "/api/admin/greetings?source=greeting&id=" + strconv.FormatInt(item.ID, 10)
	if code := do(path, false); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d", code)
	}
	if code := do(path, true); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code := do(path, true); code != http.StatusNotFound {
		t.Fatalf("second delete = %d", code)
	}
	if code := do("/api/admin/greetings?source=x&id=1", true); code != http.StatusBadRequest {
		t.Fatalf("bad source = %d", code)
	}
}

func TestAdminBypassesRequestLimit(t *testing.T) {
	repo, _, _, _ := playerFixture(t)
	server := New(repo, nil, "", "token", WithMaxPendingRequests(1))
	defer server.Close()
	post := func(token string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/requests", strings.NewReader(`{"trackId":1}`))
		req.AddCookie(&http.Cookie{Name: "karaoke_name", Value: "Singer"})
		if token != "" {
			req.Header.Set("X-Admin-Token", token)
		}
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		return w.Code
	}
	if code := post(""); code != http.StatusTooManyRequests {
		t.Fatalf("visitor = %d, want 429", code)
	}
	if code := post("wrong"); code != http.StatusTooManyRequests {
		t.Fatalf("bad token = %d, want 429", code)
	}
	if code := post("token"); code != http.StatusCreated {
		t.Fatalf("admin = %d, want 201", code)
	}
}
