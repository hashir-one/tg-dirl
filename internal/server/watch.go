package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	tgcrypto "tg-dirl/internal/crypto"
	tginternal "tg-dirl/internal/tg"
	"tg-dirl/internal/web"
)

func (s *Server) handleWatch(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.WatchPlayerEnabled() {
		http.Error(w, "Web player is disabled by administrator.", http.StatusNotFound)
		return
	}

	token := r.PathValue("token")
	msgID, err := s.signer.Verify(token)
	if err != nil {
		if errors.Is(err, tgcrypto.ErrExpiredToken) {
			writeNoStoreError(w, "Watch link has expired.", http.StatusGone)
			return
		}
		writeNoStoreError(w, "Invalid watch link.", http.StatusForbidden)
		return
	}

	meta, err := s.metaLookup.Get(r.Context(), msgID)
	if err != nil {
		if errors.Is(err, tginternal.ErrMessageNotFound) || errors.Is(err, tginternal.ErrUnsupportedMedia) {
			writeNoStoreError(w, "File not found or deleted.", http.StatusNotFound)
			return
		}
		if errors.Is(err, context.Canceled) {
			return
		}
		writeNoStoreError(w, "Failed to retrieve file metadata.", http.StatusBadGateway)
		return
	}

	if s.maybeRedirectWorker(w, r, meta, false) {
		return
	}

	baseURL := s.requestBaseURL(r)
	escapedName := url.PathEscape(meta.FileName)
	streamURL := fmt.Sprintf("%s/stream/%s/%s", baseURL, token, escapedName)
	downloadURL := fmt.Sprintf("%s/dl/%s/%s", baseURL, token, escapedName)

	isVideo, isAudio, isImage, videoType := classifyMediaForPlayer(meta.FileName, meta.MimeType)
	tier := "Bot Pool (<= 2 GB)"
	if meta.Size > s.cfg.GetLargeFileThreshold() {
		tier = "User Session Pool (> 2 GB)"
	}

	rendered := web.RenderWatchHTML(web.WatchViewData{
		BrandName:       s.cfg.GetBrandName(),
		FileName:        meta.FileName,
		FormattedSize:   formatHumanBytes(meta.Size),
		MimeType:        meta.MimeType,
		EngineTier:      tier,
		StreamURL:       streamURL,
		DownloadURL:     downloadURL,
		IsVideo:         isVideo,
		IsAudio:         isAudio,
		IsImage:         isImage,
		VideoSourceType: videoType,
	})

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(rendered))
}

func (s *Server) requestBaseURL(r *http.Request) string {
	cfgBase := strings.TrimRight(s.cfg.GetBaseURL(), "/")
	if r != nil && r.Host != "" && (cfgBase == "" || strings.Contains(cfgBase, "localhost") || strings.Contains(cfgBase, "127.0.0.1")) {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		return scheme + "://" + r.Host
	}
	if cfgBase != "" {
		return cfgBase
	}
	return "http://localhost:" + s.cfg.Port
}

func classifyMediaForPlayer(name, mimeType string) (isVideo, isAudio, isImage bool, videoType string) {
	ext := strings.ToLower(path.Ext(name))
	mime := strings.ToLower(strings.TrimSpace(mimeType))

	switch ext {
	case ".mp4", ".m4v", ".mov":
		return true, false, false, "video/mp4"
	case ".webm":
		return true, false, false, "video/webm"
	case ".mkv", ".avi", ".ts", ".flv":
		// Hint video/mp4 so Chromium attempts inline H.264/AAC MKV playback instead of blocking video/x-matroska.
		return true, false, false, "video/mp4"
	case ".mp3", ".flac", ".wav", ".aac", ".ogg", ".m4a", ".opus":
		return false, true, false, ""
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return false, false, true, ""
	}

	switch {
	case strings.HasPrefix(mime, "video/"):
		if mime == "video/x-matroska" {
			return true, false, false, "video/mp4"
		}
		return true, false, false, mime
	case strings.HasPrefix(mime, "audio/"):
		return false, true, false, ""
	case strings.HasPrefix(mime, "image/"):
		return false, false, true, ""
	default:
		return false, false, false, ""
	}
}

func formatHumanBytes(b int64) string {
	const (
		kiB = 1024
		miB = 1024 * kiB
		giB = 1024 * miB
	)
	switch {
	case b >= giB:
		return fmt.Sprintf("%.2f GiB", float64(b)/float64(giB))
	case b >= miB:
		return fmt.Sprintf("%.2f MiB", float64(b)/float64(miB))
	case b >= kiB:
		return fmt.Sprintf("%.2f KiB", float64(b)/float64(kiB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
