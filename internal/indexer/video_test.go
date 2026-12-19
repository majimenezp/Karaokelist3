package indexer

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/majimenezp/Karaokelist3/internal/catalog"
)

func box(name string, payload []byte) []byte {
	out := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(out, uint32(8+len(payload)))
	copy(out[4:], name)
	return append(out, payload...)
}

func fakeMP4(seconds uint32) []byte {
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)
	binary.BigEndian.PutUint32(mvhd[16:], seconds*1000)
	return append(box("ftyp", []byte("isom0000")), box("moov", box("mvhd", mvhd))...)
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScanIndexesVideos(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "karaoke_varios01", "Artist - Song (Karaoke)_low.mp4"), fakeMP4(180))
	writeFile(t, filepath.Join(root, "karaoke_varios01", "Singer", "Singer - Music Video.mp4"), fakeMP4(200))
	writeFile(t, filepath.Join(root, "karaoke_varios01", "old", "Karaoke Old.avi"), []byte("RIFF"))
	writeFile(t, filepath.Join(root, "karaoke_varios01", "both", "Karaoke Both.avi"), []byte("RIFF"))
	writeFile(t, filepath.Join(root, "karaoke_varios01", "both", "Karaoke Both.mp4"), fakeMP4(60))
	tracks, report, err := New().Scan(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if report.Videos != 4 || report.VideosUnconfirmed != 1 || report.VideosNeedConversion != 1 {
		t.Fatalf("report = %+v", report)
	}
	byTitle := map[string]catalog.Track{}
	for _, track := range tracks {
		if track.Kind != catalog.KindVideo {
			t.Fatalf("unexpected kind %q", track.Kind)
		}
		byTitle[track.Title] = track
	}
	song := byTitle["Song"]
	if song.Artist != "Artist" || !song.Confirmed || !song.Playable || song.DurationSeconds != 180 || song.CDGPath != song.MP3Path {
		t.Fatalf("karaoke video = %+v", song)
	}
	if clip := byTitle["Music Video"]; clip.Confirmed || !clip.Playable {
		t.Fatalf("unconfirmed video = %+v", clip)
	}
	if old := byTitle["Karaoke Old"]; !old.Confirmed || old.Playable {
		t.Fatalf("avi must need conversion: %+v", old)
	}
	if both := byTitle["Karaoke Both"]; filepath.Ext(both.CDGPath) != ".mp4" {
		t.Fatalf("mp4 must win over avi: %+v", both)
	}
}

func TestIsKaraokeVideoIgnoresCollectionFolder(t *testing.T) {
	root := "/lib"
	cases := map[string]bool{
		"/lib/karaoke_varios01/Artist/Song.mp4":            false,
		"/lib/karaoke_varios01/Artist/Song Karaoke.mp4":    true,
		"/lib/karaoke_varios01/karaoke hits/Song.mp4":      true,
		"/lib/karaoke_varios01/Artist/Song con letra.mp4":  true,
		"/lib/karaoke_varios01/Artist/Canción KARAOKÉ.mp4": true,
		"/lib/Song Karaoke.mp4":                            true,
		"/lib/karaoke/Song.mp4":                            false,
		"/lib/x/Aaron/Echoe Entertainment - Videos/Y.mp4":  false,
	}
	for path, want := range cases {
		if got := isKaraokeVideo(root, path); got != want {
			t.Errorf("isKaraokeVideo(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestCleanVideoName(t *testing.T) {
	cases := map[string]string{
		"[ Karaoke ] POQUITO A POCO":      "POQUITO A POCO",
		"Song - Artist (Versión Karaoke)": "Song - Artist",
		"Rayito-El baile_low":             "Rayito-El baile",
		"Plain Name":                      "Plain Name",
	}
	for in, want := range cases {
		if got := cleanVideoName(in); got != want {
			t.Errorf("cleanVideoName(%q) = %q, want %q", in, got, want)
		}
	}
}
