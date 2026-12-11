package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
)

const maxAPKUploadBytes int64 = 256 << 20 // 256 MiB ceiling for streaming APK upload

// AppAPKPublisher optionally mirrors an uploaded local APK into LOG_CHANNEL so Telegram /app sends instantaneously.
type AppAPKPublisher interface {
	PublishAPKFromDisk(ctx context.Context, localPath, fileName, version string, size int64) (int, error)
}

// AttachBotUsernameFn supplies the primary Telegram bot @username for website deep-links.
func (s *Server) AttachBotUsernameFn(fn func() string) {
	s.botUserFn = fn
}

// AttachAPKPublisher attaches an optional publisher capable of syncing uploaded APKs into LOG_CHANNEL.
func (s *Server) AttachAPKPublisher(pub AppAPKPublisher) {
	s.apkPubFn = pub
}

func (s *Server) localAPKPath() string {
	dir := strings.TrimSpace(s.cfg.GetDataDir())
	if dir == "" {
		return ""
	}
	primary := filepath.Join(dir, "auroraplay.apk")
	if fi, err := os.Stat(primary); err == nil && !fi.IsDir() && fi.Size() > 0 {
		return primary
	}
	legacy := filepath.Join(dir, "auroraflix.apk")
	if fi, err := os.Stat(legacy); err == nil && !fi.IsDir() && fi.Size() > 0 {
		return legacy
	}
	return primary
}

func (s *Server) localAPKWritePath() string {
	dir := strings.TrimSpace(s.cfg.GetDataDir())
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "auroraplay.apk")
}

func (s *Server) inspectAPKAvailability() (config.AppReleaseInfo, bool, os.FileInfo) {
	rel := s.cfg.GetAppReleaseInfo()
	p := s.localAPKPath()
	if p != "" {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > 0 {
			if rel.Size == 0 {
				rel.Size = fi.Size()
			}
			return rel, true, fi
		}
	}
	if rel.MsgID > 0 || rel.URL != "" {
		return rel, true, nil
	}
	return rel, false, nil
}

func (s *Server) effectiveAPKFileName(rel config.AppReleaseInfo) string {
	v := strings.TrimSpace(rel.Version)
	if v != "" && !strings.EqualFold(v, "1.0.0") {
		return tgcrypto.SanitizeFilename(fmt.Sprintf("AuroraPlay-v%s.apk", v))
	}
	name := strings.TrimSpace(rel.FileName)
	if name == "" {
		return "AuroraPlay.apk"
	}
	return tgcrypto.SanitizeFilename(name)
}

func (s *Server) handleAppAPKDownload(w http.ResponseWriter, r *http.Request) {
	if isPreviewCrawler(r.UserAgent()) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.totalRequests.Add(1)

	rel, available, _ := s.inspectAPKAvailability()
	if !available {
		writeNoStoreError(w, "AuroraPlay APK has not been published yet.", http.StatusNotFound)
		return
	}
	dlName := s.effectiveAPKFileName(rel)

	// Tier 1: Serve directly from persistent DATA_DIR disk using Range-capable ServeContent.
	if localPath := s.localAPKPath(); localPath != "" {
		if f, err := os.Open(localPath); err == nil {
			defer f.Close()
			if fi, stErr := f.Stat(); stErr == nil && !fi.IsDir() && fi.Size() > 0 {
				h := w.Header()
				h.Set("Content-Type", "application/vnd.android.package-archive")
				h.Set("Content-Disposition", tgcrypto.ContentDisposition("attachment", dlName))
				h.Set("X-Content-Type-Options", "nosniff")
				h.Set("Cache-Control", "public, max-age=60, must-revalidate")
				http.ServeContent(w, r, dlName, fi.ModTime(), f)
				return
			}
		}
	}

	// Tier 2: Stream from Telegram LOG_CHANNEL using the cluster MTProto Range streamer.
	if rel.MsgID > 0 && s.metaLookup != nil && s.streamer != nil {
		meta, err := s.metaLookup.Get(r.Context(), rel.MsgID)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			s.log.Warn("Failed resolving APK message in LOG_CHANNEL", zap.Int("msg_id", rel.MsgID), zap.Error(err))
			writeNoStoreError(w, "Failed resolving APK package from storage.", http.StatusBadGateway)
			return
		}
		if s.maybeRedirectWorker(w, r, meta, false, false) {
			return
		}

		etag := meta.ETag
		if etag == "" {
			etag = fmt.Sprintf(`"tg-apk-%d-%d"`, meta.MsgID, meta.Size)
		}
		h := w.Header()
		h.Set("Accept-Ranges", "bytes")
		h.Set("Content-Type", "application/vnd.android.package-archive")
		h.Set("Content-Disposition", tgcrypto.ContentDisposition("attachment", dlName))
		h.Set("ETag", etag)
		h.Set("Last-Modified", meta.ModTime.UTC().Format(http.TimeFormat))
		h.Set("Cache-Control", "public, no-transform, max-age=60, must-revalidate")
		h.Set("X-Content-Type-Options", "nosniff")

		if MatchesIfNoneMatch(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		rangeHdr := r.Header.Get("Range")
		if rangeHdr != "" && !CheckIfRange(r.Header.Get("If-Range"), etag, meta.ModTime) {
			rangeHdr = ""
		}
		br, hasRange, pErr := ParseRange(rangeHdr, meta.Size)
		if pErr != nil {
			h.Set("Content-Range", fmt.Sprintf("bytes */%d", meta.Size))
			http.Error(w, "Requested range not satisfiable.", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		h.Set("Content-Length", fmt.Sprintf("%d", br.Length()))
		if hasRange {
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", br.Start, br.End, meta.Size))
		}
		if r.Method == http.MethodHead {
			if hasRange {
				w.WriteHeader(http.StatusPartialContent)
			} else {
				w.WriteHeader(http.StatusOK)
			}
			return
		}

		clientIP := extractClientIP(r)
		releaseSlot, ok := s.acquireStreamSlot(clientIP, "attachment")
		if !ok {
			h.Set("Retry-After", "5")
			http.Error(w, "Too many concurrent streams. Retry shortly.", http.StatusTooManyRequests)
			return
		}
		defer releaseSlot()

		if hasRange {
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		written, sErr := s.streamer.StreamRange(r.Context(), w, meta, br.Start, br.End)
		s.bytesServed.Add(written)
		if sErr != nil && !errors.Is(sErr, context.Canceled) {
			s.log.Warn("APK stream ended with error", zap.Int("msg_id", meta.MsgID), zap.Error(sErr))
		}
		return
	}

	// Tier 3: Redirect to external APK URL (GitHub Releases / CDN).
	if rel.URL != "" {
		http.Redirect(w, r, rel.URL, http.StatusFound)
		return
	}
	writeNoStoreError(w, "AuroraPlay APK unavailable.", http.StatusNotFound)
}

func (s *Server) handleAdminUploadAppRelease(w http.ResponseWriter, r *http.Request) {
	finalPath := s.localAPKWritePath()
	if finalPath == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "DATA_DIR is not configured"})
		return
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxAPKUploadBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Expected multipart/form-data APK upload"})
		return
	}

	var version, releaseNotes, origName, shaHex string
	var written int64
	var apkUploaded bool
	tmpPath := finalPath + ".tmp"
	defer func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()

	for {
		part, pErr := mr.NextPart()
		if errors.Is(pErr, io.EOF) {
			break
		}
		if pErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": pErr.Error()})
			return
		}
		switch part.FormName() {
		case "version":
			raw, _ := io.ReadAll(io.LimitReader(part, 128))
			version = strings.TrimSpace(string(raw))
		case "release_notes":
			raw, _ := io.ReadAll(io.LimitReader(part, 2048))
			releaseNotes = strings.TrimSpace(string(raw))
		case "apk":
			origName = tgcrypto.SanitizeFilename(part.FileName())
			if !strings.HasSuffix(strings.ToLower(origName), ".apk") {
				_ = part.Close()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Uploaded file must have .apk extension"})
				return
			}
			// Read header bytes to confirm ZIP/APK PK magic before writing gigabytes/MB.
			var hdr [4]byte
			nHdr, hdrErr := io.ReadFull(part, hdr[:])
			if hdrErr != nil && !errors.Is(hdrErr, io.ErrUnexpectedEOF) {
				_ = part.Close()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Uploaded APK file is empty or unreadable"})
				return
			}
			if nHdr < 2 || hdr[0] != 'P' || hdr[1] != 'K' {
				_ = part.Close()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Invalid APK archive header"})
				return
			}
			out, oErr := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if oErr != nil {
				_ = part.Close()
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": oErr.Error()})
				return
			}
			hasher := sha256.New()
			mw := io.MultiWriter(out, hasher)
			if _, wErr := mw.Write(hdr[:nHdr]); wErr != nil {
				_ = out.Close()
				_ = part.Close()
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": wErr.Error()})
				return
			}
			nBody, cErr := io.Copy(mw, part)
			closeErr := out.Close()
			if cErr != nil {
				_ = part.Close()
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Upload interrupted: " + cErr.Error()})
				return
			}
			if closeErr != nil {
				_ = part.Close()
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": closeErr.Error()})
				return
			}
			written = int64(nHdr) + nBody
			shaHex = hex.EncodeToString(hasher.Sum(nil))
			apkUploaded = true
		}
		_ = part.Close()
	}

	if !apkUploaded || written <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Missing 'apk' file in multipart upload"})
		return
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	tmpPath = "" // moved cleanly

	if version == "" {
		version = s.cfg.GetAppReleaseInfo().Version
	}
	if origName == "" || origName == "file.bin" {
		origName = "AuroraPlay.apk"
	}

	msgID := s.cfg.GetAppReleaseInfo().MsgID
	if s.apkPubFn != nil {
		dlName := origName
		if version != "" {
			dlName = tgcrypto.SanitizeFilename(fmt.Sprintf("AuroraPlay-v%s.apk", version))
		}
		if syncedID, pubErr := s.apkPubFn.PublishAPKFromDisk(r.Context(), finalPath, dlName, version, written); pubErr != nil {
			s.log.Warn("Uploaded APK to disk but failed LOG_CHANNEL sync", zap.Error(pubErr))
		} else if syncedID > 0 {
			msgID = syncedID
		}
	}

	patch := config.RuntimePatch{
		AppVersion:      &version,
		AppAPKMsgID:     &msgID,
		AppAPKFileName:  &origName,
		AppAPKSize:      &written,
		AppAPKSHA256:    &shaHex,
		AppReleaseNotes: &releaseNotes,
	}
	if _, pErr := s.cfg.ApplyRuntimePatch(patch); pErr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": pErr.Error()})
		return
	}

	rel := s.cfg.GetAppReleaseInfo()
	s.log.Info("AuroraPlay APK published via Admin UI",
		zap.String("version", rel.Version),
		zap.Int64("size", rel.Size),
		zap.Int("log_msg_id", rel.MsgID),
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"release": rel,
	})
}
