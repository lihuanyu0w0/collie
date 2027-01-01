package collie

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/lihuanyu0w0/collie/web"
)

// ---------------------------------------------------------------- helpers

func (s *Server) expand(p string) string { return expandIn(s.home, p) }

// expandIn resolves "~", "~/x" and relative paths against a home directory.
// It uses "/" so it works for paths on another (Unix) machine too.
func expandIn(home, p string) string {
	p = strings.TrimSpace(p)
	switch {
	case p == "" || p == "~":
		return home
	case strings.HasPrefix(p, "~/"):
		return path.Join(home, p[2:])
	case !strings.HasPrefix(p, "/"):
		return path.Join(home, p)
	}
	return path.Clean(p)
}

func (s *Server) tilde(p string) string {
	if p == s.home {
		return "~"
	}
	if strings.HasPrefix(p, s.home+"/") {
		return "~" + p[len(s.home):]
	}
	return p
}

func isDir(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }

// ensureWorkerDirLocal guarantees that a worker's target cwd exists locally by
// running mkdir -p when missing. If creation fails (e.g. permission denied,
// read-only root, or an existing regular file at that path), it falls back to
// home (~) with a clear explanation instead of failing the spawn.
func ensureWorkerDirLocal(dir, home string) (resolved string, created bool, fallbackNote string, err error) {
	dir = strings.TrimSpace(dir)
	home = strings.TrimSpace(home)
	if strings.ContainsRune(dir, 0) {
		return "", false, "", fmt.Errorf("invalid directory path")
	}
	if dir == "" {
		dir = home
	}
	if dir == "" {
		return "", false, "", errors.New("directory path is empty")
	}
	if isDir(dir) {
		return dir, false, "", nil
	}
	mkErr := os.MkdirAll(dir, 0o755)
	if mkErr == nil && isDir(dir) {
		return dir, true, "", nil
	}
	if mkErr == nil {
		mkErr = errors.New("path is not a directory")
	}
	if home != "" && dir != home && isDir(home) {
		note := fmt.Sprintf("目录 %s 不存在且无法自动创建（%v），已回退到家目录 %s", dir, mkErr, home)
		return home, false, note, nil
	}
	return "", false, "", fmt.Errorf("directory %s does not exist and could not be created: %w", dir, mkErr)
}

func isMissingDirErr(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "directory not found") ||
		strings.Contains(low, "does not exist") ||
		strings.Contains(low, "no such file or directory") ||
		strings.Contains(low, "not a directory") ||
		strings.Contains(low, "invalid cwd") ||
		strings.Contains(low, "enoent")
}

func (s *Server) handleNodeEnsureDir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !decode(w, r, &body) {
		return
	}
	dir := s.expand(body.Path)
	resolved, created, fallbackNote, err := ensureWorkerDirLocal(dir, s.home)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"cwd":           resolved,
		"created":       created,
		"fallback":      fallbackNote != "",
		"fallback_note": fallbackNote,
	})
}

func (s *Server) ensureRemoteDir(ctx context.Context, machine, dir string) (resolved string, created bool, fallbackNote string, handled bool) {
	if s == nil || s.herdr == nil || machine == "" {
		return dir, false, "", false
	}
	client, err := s.herdr.Client(machine)
	if err != nil || client == nil {
		return dir, false, "", false
	}
	payload, err := json.Marshal(map[string]string{"path": dir})
	if err != nil {
		return dir, false, "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://node/api/node/ensure-dir", bytes.NewReader(payload))
	if err != nil {
		return dir, false, "", false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return dir, false, "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return dir, false, "", false
	}
	var out struct {
		Cwd          string `json:"cwd"`
		Created      bool   `json:"created"`
		Fallback     bool   `json:"fallback"`
		FallbackNote string `json:"fallback_note"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil || strings.TrimSpace(out.Cwd) == "" {
		return dir, false, "", false
	}
	return out.Cwd, out.Created, out.FallbackNote, true
}

func init() {
	_ = mime.AddExtensionType(".woff2", "font/woff2")
	_ = mime.AddExtensionType(".png", "image/png")
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

type staticAsset struct {
	raw          []byte
	gz           []byte
	hash         string
	etag         string
	gzETag       string
	contentType  string
	compressible bool
}

// hubManifestNames returns the PWA manifest name and <=16-rune short_name.
// Without an explicit alias (or duplicating "Collie"), both remain "Collie".
func hubManifestNames(alias string) (name, shortName string) {
	a := stripControlChars(alias)
	if a == "" || strings.EqualFold(a, "Collie") {
		return "Collie", "Collie"
	}
	low := strings.ToLower(a)
	if strings.HasPrefix(low, "collie · ") || strings.HasPrefix(low, "collie·") || strings.HasPrefix(low, "collie - ") {
		name = a
	} else {
		name = "Collie · " + a
	}
	if rs := []rune(name); len(rs) > 16 {
		return name, strings.TrimRight(string(rs[:15]), " ·-") + "…"
	}
	return name, name
}

func (s *Server) serveDynamicManifest(w http.ResponseWriter, r *http.Request) bool {
	if s == nil || s.herdr == nil {
		return false
	}
	name, shortName := hubManifestNames(s.herdr.MachineAlias(""))
	if name == "Collie" && shortName == "Collie" {
		return false
	}
	baseBytes, err := fs.ReadFile(s.web, "manifest.webmanifest")
	if err != nil {
		return false
	}
	var doc map[string]any
	if err := json.Unmarshal(baseBytes, &doc); err != nil || doc == nil {
		return false
	}
	doc["name"], doc["short_name"] = name, shortName
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return false
	}
	out = append(out, '\n')
	sum := sha256.Sum256(out)
	base := hex.EncodeToString(sum[:8])
	w.Header().Add("Vary", "Accept-Encoding")
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	var body []byte
	tag := `"` + base + `"`
	useGzip := r.Header.Get("Range") == "" && acceptsGzip(r)
	if useGzip {
		var buf bytes.Buffer
		if zw, zerr := gzip.NewWriterLevel(&buf, gzip.BestCompression); zerr == nil {
			if _, werr := zw.Write(out); werr == nil {
				if cerr := zw.Close(); cerr == nil && buf.Len() > 0 && buf.Len() < len(out) {
					body = buf.Bytes()
					tag = `"` + base + `-gz"`
				}
			}
		}
	}
	if len(body) == 0 {
		useGzip = false
		body = out
	}
	w.Header().Set("ETag", tag)
	if etagMatches(r, tag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	if useGzip {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	return true
}

func isCompressibleStatic(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".js", ".css", ".svg", ".webmanifest":
		return true
	}
	return false
}

func acceptsGzip(r *http.Request) bool {
	ae := r.Header.Get("Accept-Encoding")
	if ae == "" {
		return false
	}
	for _, part := range strings.Split(ae, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tok, params, hasParams := strings.Cut(part, ";")
		tok = strings.ToLower(strings.TrimSpace(tok))
		if tok != "gzip" {
			continue
		}
		if !hasParams {
			return true
		}
		q := 1.0
		for _, kv := range strings.Split(params, ";") {
			k, v, ok := strings.Cut(kv, "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = parsed
				}
			}
		}
		return q > 0
	}
	return false
}

func (s *Server) static() http.Handler {
	if s.web == nil {
		return http.NotFoundHandler()
	}
	files := http.FileServerFS(s.web)
	// Embedded files have no modification time, so browsers would guess how
	// long to keep them and run an old app.js after an upgrade. Tag each file
	// by its content, cache its gzipped representation in memory, and negotiate
	// Content-Encoding with distinct ETags for compressed vs raw responses.
	var cache sync.Map
	buildHash := web.AssetBuildHash(s.web)
	buildAsset := func(p string, b []byte, keepRaw bool) *staticAsset {
		sum := sha256.Sum256(b)
		base := hex.EncodeToString(sum[:8])
		ct := mime.TypeByExtension(path.Ext(p))
		if ct == "" {
			ct = http.DetectContentType(b)
		}
		a := &staticAsset{
			hash:         base,
			etag:         `"` + base + `"`,
			gzETag:       `"` + base + `-gz"`,
			contentType:  ct,
			compressible: isCompressibleStatic(p),
		}
		if keepRaw {
			a.raw = b
		}
		if a.compressible && len(b) > 0 {
			var buf bytes.Buffer
			zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			if err == nil {
				if _, werr := zw.Write(b); werr == nil {
					if cerr := zw.Close(); cerr == nil && buf.Len() > 0 && buf.Len() < len(b) {
						a.gz = buf.Bytes()
					}
				}
			}
		}
		return a
	}
	loadAsset := func(p string) *staticAsset {
		if v, ok := cache.Load(p); ok {
			return v.(*staticAsset)
		}
		b, err := fs.ReadFile(s.web, p)
		if err != nil {
			return nil
		}
		a := buildAsset(p, b, false)
		actual, _ := cache.LoadOrStore(p, a)
		return actual.(*staticAsset)
	}
	loadIndexWithCustomCSS := func() *staticAsset {
		const key = "index.html+custom"
		if v, ok := cache.Load(key); ok {
			return v.(*staticAsset)
		}
		b, err := fs.ReadFile(s.web, "index.html")
		if err != nil {
			return nil
		}
		if !bytes.Contains(b, []byte("/custom.css")) {
			headClose := []byte("</head>")
			if idx := bytes.Index(b, headClose); idx >= 0 {
				var buf bytes.Buffer
				buf.Grow(len(b) + len(customCSSLinkTag) + 1)
				buf.Write(b[:idx])
				buf.WriteString(customCSSLinkTag)
				buf.WriteByte('\n')
				buf.Write(b[idx:])
				b = buf.Bytes()
			} else {
				b = append(append([]byte(nil), b...), []byte(customCSSLinkTag)...)
			}
		}
		a := buildAsset("index.html", b, true)
		actual, _ := cache.LoadOrStore(key, a)
		return actual.(*staticAsset)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if p == "manifest.webmanifest" && s.serveDynamicManifest(w, r) {
			return
		}
		var a *staticAsset
		if p == "index.html" && s.hasCustomCSS() {
			a = loadIndexWithCustomCSS()
		} else {
			a = loadAsset(p)
		}
		if a != nil {
			if a.compressible {
				w.Header().Add("Vary", "Accept-Encoding")
			}
			useGzip := a.compressible && len(a.gz) > 0 && r.Header.Get("Range") == "" && acceptsGzip(r)
			tag := a.etag
			if useGzip {
				tag = a.gzETag
			}
			w.Header().Set("ETag", tag)
			qv := r.URL.Query().Get("v")
			isVersionedImmutable := p != "index.html" && p != "manifest.webmanifest" && qv != "" && (qv == a.hash || (buildHash != "" && qv == buildHash))
			if strings.HasPrefix(p, "vendor/katex/fonts/") || isVersionedImmutable {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			if etagMatches(r, tag) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			if useGzip {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Type", a.contentType)
				w.Header().Set("Content-Length", strconv.Itoa(len(a.gz)))
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write(a.gz)
				}
				return
			}
			if len(a.raw) > 0 {
				w.Header().Set("Content-Type", a.contentType)
				w.Header().Set("Content-Length", strconv.Itoa(len(a.raw)))
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write(a.raw)
				}
				return
			}
		}
		files.ServeHTTP(w, r)
	})
}

// crossSite reports a request made by a page from another origin: another
// hub's web app showing this hub's sessions.
func crossSite(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return false
	}
	u, err := url.Parse(o)
	return err != nil || u.Host != r.Host
}

// cors lets another hub's page (the browser shows several hubs in one
// sidebar) call this hub's API. Such calls carry the token themselves. No
// Access-Control-Allow-Credentials: a page asking to send our cookie fails
// the preflight, so allowing any origin hands nothing to a page that doesn't
// already hold a token.
func cors(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if crossSite(r) && strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/api/peer/") {
			hd := w.Header()
			hd.Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
			hd.Add("Vary", "Origin")
			hd.Set("Access-Control-Expose-Headers", "X-Collie-Web, X-Collie-Auth, X-File-Kind, X-File-Size, X-File-Path, X-File-Thumb, X-Thumb-Mime, X-Image-Width, X-Image-Height, X-Collie-Resolved-Path, ETag, Content-Disposition, Content-Range, Accept-Ranges")
			if r.Method == http.MethodOptions {
				hd.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PATCH, DELETE")
				hd.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Range, If-None-Match")
				hd.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		h.ServeHTTP(w, r)
	})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid JSON body"})
		return false
	}
	return true
}

func fail(w http.ResponseWriter, err error) {
	code := 502
	var he *HerdrError
	if errors.As(err, &he) {
		code = 409
		if strings.Contains(he.Code, "not_found") {
			code = 404
		}
	}
	writeJSON(w, code, map[string]any{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

type sseWriter struct {
	w http.ResponseWriter
	f http.Flusher
}

func newSSE(w http.ResponseWriter) (*sseWriter, bool) {
	f, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return nil, false
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	f.Flush()
	return &sseWriter{w, f}, true
}

func (s *sseWriter) send(event string, data []byte) error {
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	s.f.Flush()
	return nil
}

func (s *sseWriter) sendWithID(id, event string, data []byte) error {
	if id == "" {
		return s.send(event, data)
	}
	if _, err := fmt.Fprintf(s.w, "id: %s\nevent: %s\ndata: %s\n\n", id, event, data); err != nil {
		return err
	}
	s.f.Flush()
	return nil
}

func (s *sseWriter) comment() { fmt.Fprint(s.w, "event: ping\ndata: {}\n\n"); s.f.Flush() }
