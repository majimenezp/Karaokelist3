package web

import (
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

type methodMap map[string]http.HandlerFunc

func byMethod(handlers methodMap) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if handler, ok := handlers[r.Method]; ok {
			handler(w, r)
			return
		}
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func onlyGET(h http.HandlerFunc) http.HandlerFunc { return byMethod(methodMap{http.MethodGet: h}) }
func onlyDELETE(h http.HandlerFunc) http.HandlerFunc {
	return byMethod(methodMap{http.MethodDelete: h})
}
func onlyPOST(h http.HandlerFunc) http.HandlerFunc { return byMethod(methodMap{http.MethodPost: h}) }

func (s *Server) requireAdmin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h(w, r)
	}
}

// fail logs err with request context and sends only a generic message to the client.
func fail(w http.ResponseWriter, r *http.Request, status int, public string, err error) {
	log.Printf("ERROR %s %s -> %d: %v", r.Method, r.URL.Path, status, err)
	http.Error(w, public, status)
}

func internalError(w http.ResponseWriter, r *http.Request, err error) {
	fail(w, r, http.StatusInternalServerError, "internal error", err)
}

func withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil && value != http.ErrAbortHandler {
				log.Printf("PANIC %s %s: %v", r.Method, r.URL.Path, value)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// mediaHandler serves /<prefix>/<id>/(cdg|mp3|video). lookup returns the file paths for an id.
func mediaHandler(prefix string, lookup func(r *http.Request, id int64) (cdgPath, mp3Path string, err error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 3 || parts[0] != prefix || (parts[2] != "cdg" && parts[2] != "mp3" && parts[2] != "video") {
			http.NotFound(w, r)
			return
		}
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		cdgPath, mp3Path, err := lookup(r, id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		file, contentType := cdgPath, "application/octet-stream"
		switch parts[2] {
		case "mp3":
			file, contentType = mp3Path, "audio/mpeg"
		case "video":
			contentType = "video/mp4"
			if !strings.EqualFold(filepath.Ext(file), ".mp4") {
				contentType = "application/octet-stream"
			}
		}
		w.Header().Set("Content-Type", contentType)
		http.ServeFile(w, r, file)
	}
}

func runeLen(value string) int { return len([]rune(value)) }
