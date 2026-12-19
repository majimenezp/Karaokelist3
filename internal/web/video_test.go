package web

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/majimenezp/Karaokelist3/internal/catalog"
)

func fakeMP4(seconds uint32) []byte {
	box := func(name string, payload []byte) []byte {
		out := make([]byte, 8, 8+len(payload))
		binary.BigEndian.PutUint32(out, uint32(8+len(payload)))
		copy(out[4:], name)
		return append(out, payload...)
	}
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)
	binary.BigEndian.PutUint32(mvhd[16:], seconds*1000)
	data := append(box("ftyp", []byte("isom0000")), box("moov", box("mvhd", mvhd))...)
	return append(data, box("mdat", make([]byte, 2000))...)
}

func videoFixture(t *testing.T) (*catalog.Repository, *playerController, []catalog.Track) {
	t.Helper()
	dir := t.TempDir()
	mp4 := filepath.Join(dir, "Artist - Song (Karaoke).mp4")
	avi := filepath.Join(dir, "Old Karaoke.avi")
	for path, data := range map[string][]byte{mp4: fakeMP4(90), avi: []byte("RIFF")} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	repo, err := catalog.Open(filepath.Join(dir, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	tracks := []catalog.Track{
		{Title: "Song", Artist: "Artist", Kind: catalog.KindVideo, Confirmed: true, Playable: true, CDGPath: mp4, MP3Path: mp4},
		{Title: "Old", Kind: catalog.KindVideo, Confirmed: false, Playable: false, CDGPath: avi, MP3Path: avi},
	}
	if err := repo.Refresh(context.Background(), tracks); err != nil {
		t.Fatal(err)
	}
	p := newPlayerController(repo, nil)
	t.Cleanup(p.Close)
	stored, _, err := repo.Search(context.Background(), "", "", "", 10, 0)
	if err != nil || len(stored) != 2 {
		t.Fatalf("stored tracks = %d, %v", len(stored), err)
	}
	return repo, p, stored
}

func TestVideoRequestPlaysWithHeaderDuration(t *testing.T) {
	repo, p, tracks := videoFixture(t)
	ctx := context.Background()
	var song catalog.Track
	for _, track := range tracks {
		if track.Playable {
			song = track
		}
	}
	request, err := repo.Enqueue(ctx, song.ID, "Ana", "")
	if err != nil || request.Kind != catalog.KindVideo {
		t.Fatalf("Enqueue = %+v, %v", request, err)
	}
	state, err := p.Control(ctx, "play", 0, request.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != catalog.KindVideo || state.Duration != 90 || state.Status != "playing" {
		t.Fatalf("state = %+v", state)
	}
	if state, err = p.Control(ctx, "pause", 0, 0); err != nil || state.Status != "paused" {
		t.Fatalf("pause = %+v, %v", state, err)
	}
	if state, err = p.Control(ctx, "stop", 0, 0); err != nil || state.Status != "stopped" {
		t.Fatalf("stop = %+v, %v", state, err)
	}
}

func TestUnplayableVideoIsRejected(t *testing.T) {
	repo, p, tracks := videoFixture(t)
	ctx := context.Background()
	for _, track := range tracks {
		if track.Playable {
			continue
		}
		if _, err := repo.Enqueue(ctx, track.ID, "Ana", ""); !errors.Is(err, catalog.ErrNotPlayable) {
			t.Fatalf("Enqueue error = %v, want ErrNotPlayable", err)
		}
		if _, err := p.Control(ctx, "play", track.ID, 0); !errors.Is(err, errTrackUnplayable) {
			t.Fatalf("play error = %v, want errTrackUnplayable", err)
		}
	}
}

func TestVideoMediaSupportsRangeAndCatalogShowsBadges(t *testing.T) {
	repo, _, tracks := videoFixture(t)
	server := New(repo, nil, "", "token")
	defer server.Close()
	var song catalog.Track
	for _, track := range tracks {
		if track.Playable {
			song = track
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/media/"+strconv.FormatInt(song.ID, 10)+"/video", nil)
	req.Header.Set("Range", "bytes=0-9")
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent || w.Header().Get("Content-Type") != "video/mp4" || w.Body.Len() != 10 {
		t.Fatalf("range response = %d %q %d bytes", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
	}

	w = httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/catalog", nil))
	body := w.Body.String()
	for _, want := range []string{"VIDEO", "¿Karaoke?", "Convertir a MP4"} {
		if !strings.Contains(body, want) {
			t.Errorf("catalog is missing %q", want)
		}
	}
	w = httptest.NewRecorder()
	server.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/catalog?kind=cdg", nil))
	if strings.Contains(w.Body.String(), "<h2>Song</h2>") {
		t.Fatal("kind=cdg must hide video tracks")
	}
}
