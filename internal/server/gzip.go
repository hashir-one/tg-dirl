package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

var gzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

// gzipMiddleware compresses text/HTML/JSON/SVG HTTP responses when the client advertises gzip support.
// Binary downloads, APK releases, media thumbnails, and byte-range streams are bypassed directly.
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		appendVaryAcceptEncoding(w.Header())
		if r.Method == http.MethodHead || !acceptsGzip(r.Header.Get("Accept-Encoding")) || isBypassedGzipPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		grw := &gzipResponseWriter{ResponseWriter: w}
		defer grw.finish()
		next.ServeHTTP(grw, r)
	})
}

func isBypassedGzipPath(p string) bool {
	return strings.HasPrefix(p, "/dl/") ||
		strings.HasPrefix(p, "/stream/") ||
		strings.HasPrefix(p, "/meta/") ||
		strings.HasPrefix(p, "/download/") ||
		strings.HasPrefix(p, "/app/") ||
		strings.HasPrefix(p, "/api/app/thumb/")
}

func acceptsGzip(hdr string) bool {
	if hdr == "" {
		return false
	}
	for _, part := range strings.Split(hdr, ",") {
		fields := strings.Split(strings.TrimSpace(strings.ToLower(part)), ";")
		enc := strings.TrimSpace(fields[0])
		if enc != "gzip" && enc != "x-gzip" {
			continue
		}
		allowed := true
		for _, param := range fields[1:] {
			param = strings.TrimSpace(param)
			if strings.HasPrefix(param, "q=") {
				if q, err := strconv.ParseFloat(strings.TrimPrefix(param, "q="), 64); err == nil && q <= 0 {
					allowed = false
				}
			}
		}
		if allowed {
			return true
		}
	}
	return false
}

func appendVaryAcceptEncoding(h http.Header) {
	for _, existing := range h.Values("Vary") {
		for _, tok := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), "Accept-Encoding") {
				return
			}
		}
	}
	h.Add("Vary", "Accept-Encoding")
}

func isCompressibleContentType(ct string) bool {
	base := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	if strings.HasPrefix(base, "text/") {
		return true
	}
	switch base {
	case "application/json", "application/javascript", "application/x-javascript", "image/svg+xml", "application/xml", "application/metalink4+xml":
		return true
	default:
		return false
	}
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	decided     bool
	compressing bool
	wroteHeader bool
	statusCode  int
}

func (g *gzipResponseWriter) WriteHeader(statusCode int) {
	if g.wroteHeader {
		return
	}
	g.statusCode = statusCode
	g.wroteHeader = true
	g.decide(statusCode, nil)
	g.ResponseWriter.WriteHeader(statusCode)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.statusCode = http.StatusOK
		g.wroteHeader = true
		g.decide(http.StatusOK, p)
		g.ResponseWriter.WriteHeader(http.StatusOK)
	}
	if g.compressing && g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

func (g *gzipResponseWriter) decide(statusCode int, firstChunk []byte) {
	if g.decided {
		return
	}
	g.decided = true

	h := g.ResponseWriter.Header()
	if h.Get("Content-Encoding") != "" {
		return
	}
	if statusCode < 200 || statusCode >= 300 || statusCode == http.StatusNoContent || statusCode == http.StatusPartialContent {
		return
	}

	ct := h.Get("Content-Type")
	if ct == "" && len(firstChunk) > 0 {
		ct = http.DetectContentType(firstChunk)
	}
	if !isCompressibleContentType(ct) {
		return
	}

	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	gw := gzipWriterPool.Get().(*gzip.Writer)
	gw.Reset(g.ResponseWriter)
	g.gz = gw
	g.compressing = true
}

func (g *gzipResponseWriter) Flush() {
	if g.compressing && g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

func (g *gzipResponseWriter) finish() {
	if g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}
