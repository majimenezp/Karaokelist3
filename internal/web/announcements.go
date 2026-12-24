package web

import (
	"database/sql"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

const maxAnnouncementMinutes = 24 * 60

// WithListen sets the listen address used to build the connection URLs shown to guests.
func WithListen(addr string) Option { return func(s *Server) { s.listen = addr } }

// hostName returns a name that other devices can resolve. On macOS os.Hostname
// often returns a DHCP placeholder, so the Bonjour name is used instead.
func hostName() string {
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("scutil", "--get", "LocalHostName").Output()
		if name := strings.TrimSpace(string(out)); err == nil && name != "" {
			return name + ".local"
		}
	}
	name, err := os.Hostname()
	name = strings.TrimSpace(name)
	lower := strings.ToLower(name)
	if err != nil || name == "" || lower == "localhost" || strings.HasSuffix(lower, ".domain.name") {
		return ""
	}
	return name
}

func (s *Server) connectURLs() []string {
	_, port, err := net.SplitHostPort(s.listen)
	if err != nil || port == "" {
		return nil
	}
	hosts := make([]string, 0)
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		hosts = append(hosts, ip.String())
	}
	if name := hostName(); name != "" {
		hosts = append(hosts, name)
	}
	urls := make([]string, 0, len(hosts))
	for _, host := range hosts {
		urls = append(urls, "http://"+net.JoinHostPort(host, port))
	}
	return urls
}

func (s *Server) publicAnnouncements(w http.ResponseWriter, r *http.Request) {
	items, err := s.repo.Announcements(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	showQR, err := s.repo.ShowQR(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	urls := s.connectURLs()
	writeJSON(w, http.StatusOK, map[string]any{"urls": urls, "items": items, "showQR": showQR && len(urls) > 0})
}

func (s *Server) addAnnouncement(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Message string `json:"message"`
		Minutes int    `json:"minutes"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	body.Message = strings.TrimSpace(body.Message)
	if n := runeLen(body.Message); n < 1 || n > 280 {
		http.Error(w, "El anuncio debe tener entre 1 y 280 caracteres", http.StatusBadRequest)
		return
	}
	if body.Minutes < 0 || body.Minutes > maxAnnouncementMinutes {
		http.Error(w, "La duración debe estar entre 0 y 1440 minutos", http.StatusBadRequest)
		return
	}
	item, err := s.repo.AddAnnouncement(r.Context(), body.Message, body.Minutes)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) deleteAnnouncement(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "id inválido", http.StatusBadRequest)
		return
	}
	switch err := s.repo.DeleteAnnouncement(r.Context(), id); {
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "Anuncio no encontrado", http.StatusNotFound)
	case err != nil:
		internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) setShowQR(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Show bool `json:"show"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.repo.SetShowQR(r.Context(), body.Show); err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"show": body.Show})
}

func (s *Server) qrImage(w http.ResponseWriter, r *http.Request) {
	urls := s.connectURLs()
	if len(urls) == 0 {
		http.NotFound(w, r)
		return
	}
	png, err := qrcode.Encode(urls[0], qrcode.Medium, 512)
	if err != nil {
		internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

func (s *Server) deleteGreeting(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "id inválido", http.StatusBadRequest)
		return
	}
	switch r.URL.Query().Get("source") {
	case "greeting":
		err = s.repo.DeleteGreeting(r.Context(), id)
	case "song":
		err = s.player.ClearRequestMessage(r.Context(), id)
	default:
		http.Error(w, "source inválido", http.StatusBadRequest)
		return
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		http.Error(w, "Mensaje no encontrado", http.StatusNotFound)
	case err != nil:
		internalError(w, r, err)
	default:
		s.signal()
		w.WriteHeader(http.StatusNoContent)
	}
}
