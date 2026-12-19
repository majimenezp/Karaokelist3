package web

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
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
