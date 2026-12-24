package web

import (
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/majimenezp/Karaokelist3/internal/catalog"
	"github.com/majimenezp/Karaokelist3/internal/indexer"
)

//go:embed templates/* static/*
var assets embed.FS

const pageSize = 100
const maxJSONBody = 16 << 10

type Server struct {
	repo       *catalog.Repository
	indexer    *indexer.Indexer
	library    string
	adminToken string
	templates  *template.Template
	player     *playerController
	updatesMu  sync.Mutex
	updates    map[chan struct{}]struct{}
	mux        *http.ServeMux
	shutdownCh chan struct{}
	shutdown   sync.Once
	maxPending int
	listen     string
}

type CatalogPage struct {
	Tracks     []catalog.Track
	Artists    int
	Genres     int
	Query      string
	Artist     string
	Genre      string
	Kind       string
	Page       int
	Pages      int
	Total      int
	Indexed    int
	IndexError string
}

type LetterLink struct {
	Letter string
	Count  int
	Active bool
}

type DirectoryPage struct {
	Title   string
	Kind    string
	Items   []catalog.Facet
	Tracks  int
	Letters []LetterLink
}

type AdminPage struct {
	Library         string
	Tracks          []catalog.Track
	Count           int
	TransitionDelay int
}

type Option func(*Server)

// WithMaxPendingRequests limits queued songs per requester; 0 means unlimited.
func WithMaxPendingRequests(n int) Option { return func(s *Server) { s.maxPending = n } }

func New(repo *catalog.Repository, scanner *indexer.Indexer, library, token string, opts ...Option) *Server {
	t := template.Must(template.New("pages").Funcs(template.FuncMap{
		"inc": func(value int) int { return value + 1 },
		"dec": func(value int) int { return value - 1 },
	}).ParseFS(assets, "templates/*.html"))
	s := &Server{repo: repo, indexer: scanner, library: library, adminToken: token, templates: t, updates: make(map[chan struct{}]struct{}), shutdownCh: make(chan struct{})}
	for _, opt := range opts {
		opt(s)
	}
	s.player = newPlayerController(repo, s.signal)
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.home)
	mux.HandleFunc("/catalog", onlyGET(s.catalog))
	mux.HandleFunc("/artists", onlyGET(s.directory("artist")))
	mux.HandleFunc("/genres", onlyGET(s.directory("genre")))
	mux.HandleFunc("/admin", onlyGET(s.admin))
	mux.HandleFunc("/greetings", onlyGET(s.page("templates/greetings.html")))
	mux.HandleFunc("/projector", onlyGET(s.page("templates/projector.html")))
	mux.HandleFunc("/lyrics", onlyGET(s.page("templates/lyrics.html")))
	mux.Handle("/static/", http.StripPrefix("/static/", staticHandler(mustSub(assets, "static"))))
	mux.HandleFunc("/api/events", s.events)
	mux.HandleFunc("/api/state", onlyGET(s.stateHandler))
	mux.HandleFunc("/api/admin/index", onlyPOST(s.requireAdmin(s.indexLibrary)))
	mux.HandleFunc("/api/admin/clear-party", onlyPOST(s.requireAdmin(s.clearParty)))
	mux.HandleFunc("/api/admin/transition-delay", s.requireAdmin(byMethod(methodMap{http.MethodGet: s.getTransitionDelay, http.MethodPost: s.setTransitionDelay})))
	mux.HandleFunc("/api/control", onlyPOST(s.requireAdmin(s.control)))
	mux.HandleFunc("/api/profile", byMethod(methodMap{http.MethodGet: s.getProfile, http.MethodPost: s.setProfile}))
	mux.HandleFunc("/api/requests", byMethod(methodMap{http.MethodGet: s.requireAdmin(s.listRequests), http.MethodPost: s.addRequest}))
	mux.HandleFunc("/api/greetings", byMethod(methodMap{http.MethodGet: s.listGreetings, http.MethodPost: s.addGreeting}))
	mux.HandleFunc("/api/ticker", onlyGET(s.tickerGreetings))
	mux.HandleFunc("/api/announcements", onlyGET(s.publicAnnouncements))
	mux.HandleFunc("/api/qr.png", onlyGET(s.qrImage))
	mux.HandleFunc("/api/admin/announcements", s.requireAdmin(byMethod(methodMap{http.MethodPost: s.addAnnouncement, http.MethodDelete: s.deleteAnnouncement})))
	mux.HandleFunc("/api/admin/greetings", onlyDELETE(s.requireAdmin(s.deleteGreeting)))
	mux.HandleFunc("/api/admin/qr", onlyPOST(s.requireAdmin(s.setShowQR)))
	mux.HandleFunc("/media/", mediaHandler("media", func(r *http.Request, id int64) (string, string, error) {
		track, err := s.repo.Get(r.Context(), id)
		return track.CDGPath, track.MP3Path, err
	}))
	mux.HandleFunc("/request-media/", mediaHandler("request-media", func(r *http.Request, id int64) (string, string, error) {
		item, err := s.repo.Request(r.Context(), id)
		return item.CDGPath, item.MP3Path, err
	}))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	s.mux = mux
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	withRecover(s.mux).ServeHTTP(w, r)
}
func (s *Server) BeginShutdown() { s.shutdown.Do(func() { close(s.shutdownCh) }) }
func (s *Server) Close() error {
	s.BeginShutdown()
	s.player.Close()
	return nil
}

func mustSub(fsys fs.FS, dir string) fs.FS {
	result, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return result
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/catalog", http.StatusTemporaryRedirect)
}

func (s *Server) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := assets.ReadFile(name)
		if err != nil {
			http.Error(w, "page unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	}
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request) {
	page := parsePage(r.URL.Query().Get("page"))
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	artist := r.URL.Query().Get("artist")
	genre := r.URL.Query().Get("genre")
	kind := r.URL.Query().Get("kind")
	if kind != catalog.KindCDG && kind != catalog.KindVideo {
		kind = ""
	}
	tracks, total, err := s.repo.SearchKind(r.Context(), query, artist, genre, kind, pageSize, (page-1)*pageSize)
	if err != nil {
		internalError(w, r, err)
		return
	}
	artists, err := s.repo.FacetCount(r.Context(), "artist")
	if err != nil {
		internalError(w, r, err)
		return
	}
	genres, err := s.repo.FacetCount(r.Context(), "genre")
	if err != nil {
		internalError(w, r, err)
		return
	}
	count, err := s.repo.Count(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	pages := (total + pageSize - 1) / pageSize
	if pages == 0 {
		pages = 1
	}
	s.render(w, "templates/catalog.html", CatalogPage{Tracks: tracks, Artists: artists, Genres: genres, Query: query, Artist: artist, Genre: genre, Kind: kind, Page: page, Pages: pages, Total: total, Indexed: count})
}

func (s *Server) directory(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		items, err := s.repo.Facets(r.Context(), kind)
		if err != nil {
			internalError(w, r, err)
			return
		}
		title := "Artistas"
		if kind == "genre" {
			title = "Géneros"
		}
		count, _ := s.repo.Count(r.Context())
		page := DirectoryPage{Title: title, Kind: kind, Items: items, Tracks: count}
		if kind == "artist" {
			page.Items, page.Letters = filterByLetter(items, r.URL.Query().Get("letter"))
		}
		s.render(w, "templates/directory.html", page)
	}
}

func (s *Server) admin(w http.ResponseWriter, r *http.Request) {
	tracks, _, err := s.repo.Search(r.Context(), "", "", "", 1000, 0)
	if err != nil {
		internalError(w, r, err)
		return
	}
	count, err := s.repo.Count(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	delay, err := s.repo.TransitionDelay(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.render(w, "templates/admin.html", AdminPage{Library: s.library, Tracks: tracks, Count: count, TransitionDelay: delay})
}

func (s *Server) render(w http.ResponseWriter, name string, data interface{}) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.templates.ExecuteTemplate(w, path.Base(name), data); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

func (s *Server) indexLibrary(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !decodeJSON(w, r, &body) {
		return
	}
	tracks, report, err := s.indexer.Scan(r.Context(), s.library)
	if err == nil {
		err = s.repo.Refresh(r.Context(), tracks)
	}
	if err != nil {
		log.Printf("ERROR index library %s: %v", s.library, err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]interface{}{"error": err.Error(), "report": report})
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) clearParty(w http.ResponseWriter, r *http.Request) {
	var body struct{}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.player.ClearParty(r.Context()); err != nil {
		fail(w, r, http.StatusInternalServerError, "No se pudo limpiar la cola y los mensajes", err)
		return
	}
	writeJSON(w, http.StatusOK, s.player.State())
}

func (s *Server) getTransitionDelay(w http.ResponseWriter, r *http.Request) {
	seconds, err := s.repo.TransitionDelay(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"seconds": seconds})
}

func (s *Server) setTransitionDelay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Seconds int `json:"seconds"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Seconds < 0 || body.Seconds > 120 {
		http.Error(w, "El tiempo debe estar entre 0 y 120 segundos", http.StatusBadRequest)
		return
	}
	if err := s.repo.SetTransitionDelay(r.Context(), body.Seconds); err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"seconds": body.Seconds})
}

func (s *Server) authorized(r *http.Request) bool {
	return s.adminToken != "" && r.Header.Get("X-Admin-Token") == s.adminToken
}

func (s *Server) stateHandler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.player.State())
}

func (s *Server) getProfile(w http.ResponseWriter, r *http.Request) {
	name, _ := profileName(r)
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}

func (s *Server) setProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if n := runeLen(body.Name); n < 1 || n > 50 {
		http.Error(w, "El nombre debe tener entre 1 y 50 caracteres", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "karaoke_name", Value: url.QueryEscape(body.Name), Path: "/", MaxAge: 31536000, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]string{"name": body.Name})
}

func profileName(r *http.Request) (string, bool) {
	cookie, err := r.Cookie("karaoke_name")
	if err != nil {
		return "", false
	}
	name, err := url.QueryUnescape(cookie.Value)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(name), true
}

func (s *Server) listRequests(w http.ResponseWriter, r *http.Request) {
	items, err := s.repo.Requests(r.Context(), false)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// visitorName returns the visitor's display name or writes a 400 response.
func visitorName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name, ok := profileName(r)
	if !ok || name == "" {
		http.Error(w, "Primero indica tu nombre", http.StatusBadRequest)
		return "", false
	}
	return name, true
}

func (s *Server) addRequest(w http.ResponseWriter, r *http.Request) {
	name, ok := visitorName(w, r)
	if !ok {
		return
	}
	var body struct {
		TrackID int64  `json:"trackId"`
		Message string `json:"message"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Message = strings.TrimSpace(body.Message)
	if runeLen(body.Message) > 280 {
		http.Error(w, "El mensaje no puede exceder 280 caracteres", http.StatusBadRequest)
		return
	}
	limit := s.maxPending
	if s.authorized(r) {
		limit = 0
	}
	item, err := s.repo.EnqueueWithLimit(r.Context(), body.TrackID, name, body.Message, limit)
	switch {
	case errors.Is(err, catalog.ErrRequestLimit):
		http.Error(w, fmt.Sprintf("Ya tienes %d canciones en la cola. Espera a que se reproduzca alguna.", s.maxPending), http.StatusTooManyRequests)
		return
	case errors.Is(err, catalog.ErrNotPlayable):
		http.Error(w, "Este video aún no se puede reproducir: necesita conversión a MP4.", http.StatusConflict)
		return
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "No se pudo agregar la canción", http.StatusBadRequest)
		return
	case err != nil:
		fail(w, r, http.StatusInternalServerError, "No se pudo agregar la canción", err)
		return
	}
	s.signal()
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) listGreetings(w http.ResponseWriter, r *http.Request) {
	items, err := s.repo.Greetings(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) addGreeting(w http.ResponseWriter, r *http.Request) {
	name, ok := visitorName(w, r)
	if !ok {
		return
	}
	var body struct {
		Message string `json:"message"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Message = strings.TrimSpace(body.Message)
	if n := runeLen(body.Message); n < 1 || n > 280 {
		http.Error(w, "El saludo debe tener entre 1 y 280 caracteres", http.StatusBadRequest)
		return
	}
	item, err := s.repo.AddGreeting(r.Context(), name, body.Message)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.signal()
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) tickerGreetings(w http.ResponseWriter, r *http.Request) {
	items, err := s.repo.TickerGreetings(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) signal() {
	s.updatesMu.Lock()
	defer s.updatesMu.Unlock()
	for subscriber := range s.updates {
		select {
		case subscriber <- struct{}{}:
		default:
		}
	}
}

func (s *Server) subscribe() (chan struct{}, func()) {
	updates := make(chan struct{}, 1)
	s.updatesMu.Lock()
	s.updates[updates] = struct{}{}
	s.updatesMu.Unlock()
	return updates, func() { s.updatesMu.Lock(); delete(s.updates, updates); s.updatesMu.Unlock() }
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	updates, unsubscribe := s.subscribe()
	defer unsubscribe()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		data, _ := json.Marshal(s.player.State())
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		flusher.Flush()
		select {
		case <-s.shutdownCh:
			return
		case <-r.Context().Done():
			return
		case <-ticker.C:
		case <-updates:
		}
	}
}

func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Action    string `json:"action"`
		TrackID   int64  `json:"trackId"`
		RequestID int64  `json:"requestId"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	state, err := s.player.Control(r.Context(), request.Action, request.TrackID, request.RequestID)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, errTrackNotFound), errors.Is(err, errRequestNotFound):
			status = http.StatusNotFound
		case errors.Is(err, errNoPausedTrack), errors.Is(err, errDurationUnknown), errors.Is(err, errRequestNotRemovable), errors.Is(err, errTrackUnplayable):
			status = http.StatusConflict
		case errors.Is(err, errInvalidPlayerAction):
			status = http.StatusBadRequest
		}
		if status == http.StatusInternalServerError {
			internalError(w, r, err)
			return
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func writeJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write json: %v", err)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst interface{}) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid request", http.StatusBadRequest)
		}
		return false
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

func parsePage(value string) int {
	page, err := strconv.Atoi(value)
	if err != nil || page < 1 {
		return 1
	}
	return page
}

func facetLetter(item catalog.Facet) string {
	if item.Value == "__none" {
		return "#"
	}
	for _, r := range catalog.Normalize(item.Label) {
		if unicode.IsLetter(r) {
			return string(unicode.ToUpper(r))
		}
		break
	}
	return "#"
}

// filterByLetter keeps the items under one initial and returns the letter index.
// An unknown or empty letter selects the first one available.
func filterByLetter(items []catalog.Facet, selected string) ([]catalog.Facet, []LetterLink) {
	counts := map[string]int{}
	for _, item := range items {
		counts[facetLetter(item)]++
	}
	letters := make([]string, 0, len(counts))
	for letter := range counts {
		letters = append(letters, letter)
	}
	sort.Slice(letters, func(i, j int) bool {
		if (letters[i] == "#") != (letters[j] == "#") {
			return letters[j] == "#"
		}
		return letters[i] < letters[j]
	})
	selected = strings.ToUpper(strings.TrimSpace(selected))
	if counts[selected] == 0 && len(letters) > 0 {
		selected = letters[0]
	}
	links := make([]LetterLink, 0, len(letters))
	for _, letter := range letters {
		links = append(links, LetterLink{Letter: letter, Count: counts[letter], Active: letter == selected})
	}
	filtered := make([]catalog.Facet, 0, counts[selected])
	for _, item := range items {
		if facetLetter(item) == selected {
			filtered = append(filtered, item)
		}
	}
	return filtered, links
}
