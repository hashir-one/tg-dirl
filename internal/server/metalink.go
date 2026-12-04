package server

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	tgcrypto "tg-dirl/internal/crypto"
	tginternal "tg-dirl/internal/tg"
)

type metalinkV4 struct {
	XMLName xml.Name       `xml:"metalink"`
	Xmlns   string         `xml:"xmlns,attr"`
	File    metalinkV4File `xml:"file"`
}

type metalinkV4File struct {
	Name string          `xml:"name,attr"`
	Size int64           `xml:"size"`
	URLs []metalinkV4URL `xml:"url"`
}

type metalinkV4URL struct {
	Priority int    `xml:"priority,attr"`
	Location string `xml:"location,attr,omitempty"`
	Href     string `xml:",chardata"`
}

type metalinkV3 struct {
	XMLName xml.Name        `xml:"metalink"`
	Version string          `xml:"version,attr"`
	Xmlns   string          `xml:"xmlns,attr"`
	Files   metalinkV3Files `xml:"files"`
}

type metalinkV3Files struct {
	File metalinkV3File `xml:"file"`
}

type metalinkV3File struct {
	Name      string              `xml:"name,attr"`
	Size      int64               `xml:"size"`
	Resources metalinkV3Resources `xml:"resources"`
}

type metalinkV3Resources struct {
	URLs []metalinkV3URL `xml:"url"`
}

type metalinkV3URL struct {
	Type           string `xml:"type,attr"`
	Preference     int    `xml:"preference,attr"`
	MaxConnections int    `xml:"maxconnections,attr"`
	Href           string `xml:",chardata"`
}

func (s *Server) handleMetalink(w http.ResponseWriter, r *http.Request) {
	if isPreviewCrawler(r.UserAgent()) {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	token := r.PathValue("token")
	msgID, err := s.signer.Verify(token)
	if err != nil {
		if errors.Is(err, tgcrypto.ErrExpiredToken) {
			writeNoStoreError(w, "Metalink has expired.", http.StatusGone)
			return
		}
		writeNoStoreError(w, "Invalid download token.", http.StatusForbidden)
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

	rawName := strings.ToLower(strings.TrimSpace(r.PathValue("filename")))
	useV3 := strings.HasSuffix(rawName, ".metalink")

	baseURL := s.requestBaseURL(r)
	escapedName := url.PathEscape(meta.FileName)

	includeSelf := s.cfg.GetWorkerIncludeSelf()
	routingMode := s.cfg.GetWorkerRoutingMode()
	strictOffload := !s.cfg.IsWorkerMode() && !includeSelf && len(s.cfg.GetWorkerNodes()) > 0 && (routingMode == "redirect" || routingMode == "split")

	var mirrorURLs []string
	if s.nodes != nil && !s.cfg.IsWorkerMode() {
		for _, mBase := range s.nodes.HealthyMirrors() {
			mirrorURLs = append(mirrorURLs, fmt.Sprintf("%s/dl/%s/%s", mBase, token, escapedName))
		}
	}

	if strictOffload && len(mirrorURLs) == 0 {
		w.Header().Set("Retry-After", "5")
		writeNoStoreError(w, "Remote download workers are temporarily unavailable. Please retry shortly.", http.StatusServiceUnavailable)
		return
	}

	// Include this node directly (?local=1) only when main is allowed to stream.
	if !strictOffload {
		mirrorURLs = append(mirrorURLs, fmt.Sprintf("%s/dl/%s/%s?local=1", baseURL, token, escapedName))
	}

	safeName := tgcrypto.SanitizeFilename(meta.FileName)
	var out []byte
	var contentType, outFileName string

	if useV3 {
		urls := make([]metalinkV3URL, 0, len(mirrorURLs))
		for _, u := range mirrorURLs {
			urls = append(urls, metalinkV3URL{
				Type:           "http",
				Preference:     100,
				MaxConnections: 8,
				Href:           u,
			})
		}
		doc := metalinkV3{
			Version: "3.0",
			Xmlns:   "http://www.metalinker.org/",
			Files: metalinkV3Files{
				File: metalinkV3File{
					Name:      safeName,
					Size:      meta.Size,
					Resources: metalinkV3Resources{URLs: urls},
				},
			},
		}
		b, mErr := xml.MarshalIndent(doc, "", "  ")
		if mErr != nil {
			http.Error(w, "XML render failed", http.StatusInternalServerError)
			return
		}
		out = append([]byte(xml.Header), b...)
		contentType = "application/metalink+xml; charset=utf-8"
		outFileName = safeName + ".metalink"
	} else {
		urls := make([]metalinkV4URL, 0, len(mirrorURLs))
		for _, u := range mirrorURLs {
			urls = append(urls, metalinkV4URL{
				Priority: 1,
				Href:     u,
			})
		}
		doc := metalinkV4{
			Xmlns: "urn:ietf:params:xml:ns:metalink",
			File: metalinkV4File{
				Name: safeName,
				Size: meta.Size,
				URLs: urls,
			},
		}
		b, mErr := xml.MarshalIndent(doc, "", "  ")
		if mErr != nil {
			http.Error(w, "XML render failed", http.StatusInternalServerError)
			return
		}
		out = append([]byte(xml.Header), b...)
		contentType = "application/metalink4+xml; charset=utf-8"
		outFileName = safeName + ".meta4"
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", tgcrypto.ContentDisposition("attachment", outFileName))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}
