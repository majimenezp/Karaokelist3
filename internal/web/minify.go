package web

import (
	"bytes"
	"io/fs"
	"log"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/tdewolff/minify/v2"
	"github.com/tdewolff/minify/v2/css"
	"github.com/tdewolff/minify/v2/js"
)

type staticFile struct {
	contentType string
	data        []byte
}

// staticHandler serves embedded assets, minifying CSS and JS once at startup.
func staticHandler(fsys fs.FS) http.Handler {
	m := minify.New()
	m.AddFunc("text/css", css.Minify)
	m.AddFunc("application/javascript", js.Minify)
	files := map[string]staticFile{}
	started := time.Now()
	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		file := staticFile{contentType: "application/octet-stream", data: data}
		var mediaType string
		switch path.Ext(name) {
		case ".css":
			mediaType, file.contentType = "text/css", "text/css; charset=utf-8"
		case ".js":
			mediaType, file.contentType = "application/javascript", "application/javascript; charset=utf-8"
		}
		if mediaType != "" {
			if small, minErr := m.Bytes(mediaType, data); minErr != nil {
				log.Printf("ERROR minify %s: %v; serving original", name, minErr)
			} else {
				file.data = small
			}
		}
		files[name] = file
		return nil
	})
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", file.contentType)
		http.ServeContent(w, r, "", started, bytes.NewReader(file.data))
	})
}
