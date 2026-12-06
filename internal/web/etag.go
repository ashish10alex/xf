package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ashish10alex/xf/internal/webtheme"
)

// The page's files carry an ETag from their content, so a reload, which
// revalidates each one (Cache-Control: no-cache), is answered 304 Not
// Modified instead of sending every module again. The files built into xf
// don't change while it runs; each file's ETag is hashed lazily on its
// first request so startup never hashes unused assets. Those XF_WEB_ASSETS
// serves have their modification time instead, which http.FileServer sends
// as Last-Modified.

func etagOf(b []byte) string {
	sum := sha256.Sum256(b)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

var builtInTags sync.Map // map[string]string (asset path -> ETag, or "" if absent)

// assetTag sets the ETag of the built-in file r asks for, if it is one.
func assetTag(w http.ResponseWriter, r *http.Request, static fs.FS) {
	if static == nil {
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if v, ok := builtInTags.Load(name); ok {
		if tag := v.(string); tag != "" {
			w.Header().Set("ETag", tag)
		}
		return
	}
	tag := ""
	if b, err := fs.ReadFile(static, name); err == nil {
		tag = etagOf(b)
	}
	builtInTags.Store(name, tag)
	if tag != "" {
		w.Header().Set("ETag", tag)
	}
}

var themesTag = sync.OnceValue(func() string { return etagOf([]byte(webtheme.CSS())) })

// themesCSS is themes.css: every theme's colours (see webtheme.CSS).
func themesCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", themesTag())
	http.ServeContent(w, r, "themes.css", time.Time{}, bytes.NewReader([]byte(webtheme.CSS())))
}
