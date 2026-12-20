package indexer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bogem/id3v2/v2"
	"github.com/majimenezp/Karaokelist3/internal/catalog"
	"github.com/majimenezp/Karaokelist3/internal/video"
)

var trackPrefix = regexp.MustCompile(`^\s*(\d+)\s*[\s._-]+\s*(.*?)\s*$`)
var genericTitle = regexp.MustCompile(`(?i)^track\s*\d+$`)

type Report struct {
	Pairs        int
	CDGOnly      int
	MP3Only      int
	UnreadableID int
	EmptyCDG     int
	Videos       int
	// VideosUnconfirmed counts videos whose path does not say they are karaoke.
	VideosUnconfirmed int
	// VideosNeedConversion counts videos in a format browsers cannot play (not MP4).
	VideosNeedConversion int
}

// karaokeKeywords mark a video as karaoke when found in its path.
var karaokeKeywords = []string{"karaoke", "con letra", "instrumental", "sing along", "singalong"}

var videoExts = map[string]bool{".mp4": true, ".avi": true, ".wmv": true, ".mpg": true, ".mpeg": true}

var karaokeTag = regexp.MustCompile(`(?i)\s*[\(\[][^\)\]]*(karaoke|con letra)[^\)\]]*[\)\]]`)
var lowSuffix = regexp.MustCompile(`(?i)_low$`)

type Indexer struct{}

func New() *Indexer { return &Indexer{} }

type pair struct{ cdg, mp3 string }

func (i *Indexer) Scan(ctx context.Context, root string) ([]catalog.Track, Report, error) {
	if err := ctx.Err(); err != nil {
		return nil, Report{}, err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, Report{}, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, Report{}, err
	}
	if !info.IsDir() {
		return nil, Report{}, fmt.Errorf("library path is not a directory: %s", root)
	}
	pairs := map[string]*pair{}
	videos := map[string]string{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".cdg" && ext != ".mp3" && !videoExts[ext] {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		key := strings.ToLower(strings.TrimSuffix(filepath.Clean(rel), filepath.Ext(rel)))
		if videoExts[ext] {
			// When a convertible file and its MP4 coexist, the MP4 wins.
			if current, ok := videos[key]; !ok || ext == ".mp4" || strings.ToLower(filepath.Ext(current)) != ".mp4" {
				videos[key] = path
			}
			return nil
		}
		if pairs[key] == nil {
			pairs[key] = &pair{}
		}
		if ext == ".cdg" {
			pairs[key].cdg = path
		} else {
			pairs[key].mp3 = path
		}
		return nil
	})
	if err != nil {
		return nil, Report{}, err
	}

	report := Report{}
	tracks := make([]catalog.Track, 0, len(pairs))
	keys := make([]string, 0, len(pairs))
	for key := range pairs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, report, err
		}
		files := pairs[key]
		if files.cdg == "" {
			report.MP3Only++
			continue
		}
		if files.mp3 == "" {
			report.CDGOnly++
			continue
		}
		info, err := os.Stat(files.cdg)
		if err != nil {
			return nil, report, err
		}
		if info.Size() == 0 {
			report.EmptyCDG++
			continue
		}
		track, id3Err := readTrack(ctx, files.cdg, files.mp3)
		if id3Err != nil {
			if ctx.Err() != nil {
				return nil, report, ctx.Err()
			}
			report.UnreadableID++
		}
		track.SearchKey = catalog.Normalize(strings.Join([]string{track.Title, track.Artist, track.Album, track.Collection, track.Genre}, " "))
		track.Kind, track.Confirmed, track.Playable = catalog.KindCDG, true, true
		tracks = append(tracks, track)
	}
	report.Pairs = len(tracks)
	videoKeys := make([]string, 0, len(videos))
	for key := range videos {
		videoKeys = append(videoKeys, key)
	}
	sort.Strings(videoKeys)
	for _, key := range videoKeys {
		if err := ctx.Err(); err != nil {
			return nil, report, err
		}
		track, err := readVideo(root, videos[key])
		if err != nil {
			report.UnreadableID++
		}
		report.Videos++
		if !track.Confirmed {
			report.VideosUnconfirmed++
		}
		if !track.Playable {
			report.VideosNeedConversion++
		}
		track.SearchKey = catalog.Normalize(strings.Join([]string{track.Title, track.Artist, track.Collection}, " "))
		tracks = append(tracks, track)
	}
	if len(tracks) == 0 {
		return nil, report, fmt.Errorf("no matching .cdg+.mp3 pairs or videos found under %s", root)
	}
	return tracks, report, nil
}

// isKaraokeVideo checks the path below the library root. The first folder is
// skipped because it names a whole collection (for example "karaoke_varios01").
func isKaraokeVideo(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) > 1 {
		parts = parts[1:]
	}
	name := catalog.Normalize(strings.Join(parts, "/"))
	for _, keyword := range karaokeKeywords {
		if strings.Contains(name, keyword) {
			return true
		}
	}
	return false
}

func cleanVideoName(base string) string {
	base = karaokeTag.ReplaceAllString(base, "")
	base = lowSuffix.ReplaceAllString(strings.TrimSpace(base), "")
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(base), " -_"))
}

// readVideo never fails to return a track; the error only reports an unreadable duration.
func readVideo(root, path string) (catalog.Track, error) {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	cleaned := cleanVideoName(base)
	trackNo, artist, title := parseFilename(cleaned)
	if title == "" {
		title = base
	}
	track := catalog.Track{
		Title:       title,
		Artist:      artist,
		Collection:  filepath.Base(filepath.Dir(path)),
		TrackNumber: trackNo,
		CDGPath:     path,
		MP3Path:     path,
		Kind:        catalog.KindVideo,
		Confirmed:   isKaraokeVideo(root, path),
	}
	duration, err := video.Duration(path)
	if err == nil && duration > 0 {
		track.DurationSeconds = duration
		track.Playable = strings.EqualFold(filepath.Ext(path), ".mp4")
		return track, nil
	}
	if err == nil || errors.Is(err, video.ErrUnsupported) {
		return track, nil
	}
	return track, err
}

func readTrack(ctx context.Context, cdgPath, mp3Path string) (catalog.Track, error) {
	if err := ctx.Err(); err != nil {
		return catalog.Track{}, err
	}
	base := strings.TrimSuffix(filepath.Base(mp3Path), filepath.Ext(mp3Path))
	trackNo, filenameArtist, filenameTitle := parseFilename(base)
	track := catalog.Track{
		Title:       filenameTitle,
		Artist:      filenameArtist,
		Collection:  filepath.Base(filepath.Dir(mp3Path)),
		TrackNumber: trackNo,
		CDGPath:     cdgPath,
		MP3Path:     mp3Path,
	}
	if track.Title == "" {
		track.Title = base
	}
	duration, err := catalog.CDGDuration(cdgPath)
	if err != nil {
		return track, err
	}
	track.DurationSeconds = duration

	file, err := os.Open(mp3Path)
	if err != nil {
		return track, err
	}
	defer file.Close()
	tag, err := id3v2.ParseReader(contextReader{ctx: ctx, reader: file}, id3v2.Options{Parse: true, ParseFrames: []string{"Title", "Artist", "Album", "Genre"}})
	if err != nil {
		return track, err
	}
	if err := ctx.Err(); err != nil {
		return track, err
	}
	if value := cleanTag(tag.Title()); value != "" && !genericTitle.MatchString(value) {
		track.Title = value
	}
	if value := cleanTag(tag.Artist()); value != "" {
		track.Artist = value
	}
	if value := cleanTag(tag.Album()); value != "" && !strings.EqualFold(value, "unknown") {
		track.Album = value
	}
	track.Genre = cleanTag(tag.Genre())
	return track, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func parseFilename(base string) (int, string, string) {
	trackNo := 0
	remainder := strings.TrimSpace(base)
	if match := trackPrefix.FindStringSubmatch(remainder); match != nil {
		trackNo, _ = strconv.Atoi(match[1])
		remainder = strings.TrimSpace(match[2])
	}
	parts := strings.SplitN(remainder, " - ", 2)
	if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
		return trackNo, strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	}
	return trackNo, "", remainder
}

func cleanTag(value string) string {
	return strings.TrimSpace(strings.Trim(value, "\x00\ufeff"))
}
