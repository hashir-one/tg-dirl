package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap/zapcore"
)

const (
	maxLogEntries  = 250
	maxRecentFiles = 150
	bwWindowSec    = 60
	recentFileName = "recent_files.json"
)

// LogEntry is a structured in-memory log record surfaced in the Admin Panel.
type LogEntry struct {
	Timestamp time.Time      `json:"ts"`
	Level     string         `json:"level"`
	Logger    string         `json:"logger,omitempty"`
	Message   string         `json:"msg"`
	Fields    map[string]any `json:"fields,omitempty"`
}

type logStorage struct {
	mu      sync.RWMutex
	entries []LogEntry
}

// LogSink captures logs across all derived Named/With loggers into a single bounded ring buffer.
type LogSink struct {
	lvl     zapcore.LevelEnabler
	storage *logStorage
	fields  []zapcore.Field
}

// NewLogSink creates a shared ring-buffer zapcore.Core capturing up to 250 entries.
func NewLogSink(lvl zapcore.LevelEnabler) *LogSink {
	if lvl == nil {
		lvl = zapcore.InfoLevel
	}
	return &LogSink{
		lvl:     lvl,
		storage: &logStorage{entries: make([]LogEntry, 0, maxLogEntries)},
	}
}

func (s *LogSink) Enabled(l zapcore.Level) bool {
	return s.lvl.Enabled(l)
}

func (s *LogSink) With(fields []zapcore.Field) zapcore.Core {
	combined := make([]zapcore.Field, len(s.fields)+len(fields))
	copy(combined, s.fields)
	copy(combined[len(s.fields):], fields)
	return &LogSink{
		lvl:     s.lvl,
		storage: s.storage,
		fields:  combined,
	}
}

func (s *LogSink) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if s.Enabled(ent.Level) {
		return ce.AddCore(ent, s)
	}
	return ce
}

func (s *LogSink) Write(ent zapcore.Entry, fields []zapcore.Field) error {
	enc := zapcore.NewMapObjectEncoder()
	for _, f := range s.fields {
		f.AddTo(enc)
	}
	for _, f := range fields {
		f.AddTo(enc)
	}

	var fMap map[string]any
	if len(enc.Fields) > 0 {
		fMap = make(map[string]any, len(enc.Fields))
		for k, v := range enc.Fields {
			switch val := v.(type) {
			case error:
				fMap[k] = val.Error()
			case fmt.Stringer:
				fMap[k] = val.String()
			default:
				fMap[k] = v
			}
		}
	}

	rec := LogEntry{
		Timestamp: ent.Time.UTC(),
		Level:     ent.Level.String(),
		Logger:    ent.LoggerName,
		Message:   ent.Message,
		Fields:    fMap,
	}

	s.storage.mu.Lock()
	if len(s.storage.entries) >= maxLogEntries {
		copy(s.storage.entries, s.storage.entries[1:])
		s.storage.entries[len(s.storage.entries)-1] = rec
	} else {
		s.storage.entries = append(s.storage.entries, rec)
	}
	s.storage.mu.Unlock()
	return nil
}

func (s *LogSink) Sync() error { return nil }

// Entries returns newest-first log entries matching optional levelFilter.
func (s *LogSink) Entries(levelFilter string, limit int) []LogEntry {
	if s == nil || s.storage == nil {
		return nil
	}
	want := strings.ToLower(strings.TrimSpace(levelFilter))
	if limit <= 0 || limit > maxLogEntries {
		limit = maxLogEntries
	}

	s.storage.mu.RLock()
	defer s.storage.mu.RUnlock()

	out := make([]LogEntry, 0, min(limit, len(s.storage.entries)))
	for i := len(s.storage.entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := s.storage.entries[i]
		if want != "" && want != "all" && strings.ToLower(e.Level) != want {
			continue
		}
		out = append(out, e)
	}
	return out
}

// BandwidthPoint is a 1-second bandwidth bucket for live dashboard graphing.
type BandwidthPoint struct {
	UnixSec int64 `json:"unix_sec"`
	Bytes   int64 `json:"bytes"`
}

// BandwidthTracker maintains a 60-second ring buffer of streamed byte counts.
type BandwidthTracker struct {
	mu      sync.Mutex
	buckets [bwWindowSec]BandwidthPoint
	nowFn   func() time.Time
}

// NewBandwidthTracker initializes a BandwidthTracker.
func NewBandwidthTracker() *BandwidthTracker {
	return &BandwidthTracker{nowFn: time.Now}
}

// Record adds bytes streamed in the current second.
func (bt *BandwidthTracker) Record(bytes int64) {
	if bt == nil || bytes <= 0 {
		return
	}
	sec := bt.nowFn().Unix()
	idx := int(sec % bwWindowSec)
	if idx < 0 {
		idx += bwWindowSec
	}

	bt.mu.Lock()
	if bt.buckets[idx].UnixSec != sec {
		bt.buckets[idx] = BandwidthPoint{UnixSec: sec, Bytes: bytes}
	} else {
		bt.buckets[idx].Bytes += bytes
	}
	bt.mu.Unlock()
}

// Series returns the ordered points over the last seconds (up to 60s), plus average recent bytes/sec
// over the last 3 completed/active seconds.
func (bt *BandwidthTracker) Series(seconds int) ([]BandwidthPoint, float64) {
	if seconds <= 0 || seconds > bwWindowSec {
		seconds = bwWindowSec
	}
	nowSec := bt.nowFn().Unix()
	cutoff := nowSec - int64(seconds) + 1

	bt.mu.Lock()
	bySec := make(map[int64]int64, bwWindowSec)
	for _, p := range bt.buckets {
		if p.UnixSec >= cutoff && p.UnixSec <= nowSec {
			bySec[p.UnixSec] = p.Bytes
		}
	}
	bt.mu.Unlock()

	out := make([]BandwidthPoint, 0, seconds)
	var recentSum int64
	for s := cutoff; s <= nowSec; s++ {
		b := bySec[s]
		out = append(out, BandwidthPoint{UnixSec: s, Bytes: b})
		if s >= nowSec-2 {
			recentSum += b
		}
	}
	return out, float64(recentSum) / 3.0
}

// RecentFile summarizes a generated direct-link item tracked for the Admin Panel.
type RecentFile struct {
	MsgID       int       `json:"msg_id"`
	Token       string    `json:"token"`
	FileName    string    `json:"file_name"`
	Size        int64     `json:"size"`
	MimeType    string    `json:"mime_type"`
	Engine      string    `json:"engine"`
	RequestedBy int64     `json:"requested_by"`
	Downloads   int64     `json:"downloads"`
	CreatedAt   time.Time `json:"created_at"`
}

// Store holds shared runtime observability state (bandwidth, logs, recent files).
type Store struct {
	dataDir   string
	Bandwidth *BandwidthTracker
	Logs      *LogSink

	mu      sync.RWMutex
	files   []RecentFile
	dirty   bool
	saving  bool
}

// NewStore initializes a state Store backed optionally by dataDir/recent_files.json.
func NewStore(dataDir string, logs *LogSink) *Store {
	s := &Store{
		dataDir:   strings.TrimSpace(dataDir),
		Bandwidth: NewBandwidthTracker(),
		Logs:      logs,
		files:     make([]RecentFile, 0, maxRecentFiles),
	}
	s.loadRecentFiles()
	return s
}

func (s *Store) loadRecentFiles() {
	if s.dataDir == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.dataDir, recentFileName))
	if err != nil {
		return
	}
	var list []RecentFile
	if err := json.Unmarshal(raw, &list); err != nil {
		return
	}
	if len(list) > maxRecentFiles {
		list = list[:maxRecentFiles]
	}
	s.mu.Lock()
	s.files = list
	s.mu.Unlock()
}

// RecordFile inserts or moves rec to the front of recent files (preserving existing download count on duplicate msgID).
func (s *Store) RecordFile(rec RecentFile) {
	if s == nil || rec.MsgID <= 0 {
		return
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}

	s.mu.Lock()
	for i := range s.files {
		if s.files[i].MsgID == rec.MsgID {
			if rec.Downloads == 0 {
				rec.Downloads = s.files[i].Downloads
			}
			s.files = append(s.files[:i], s.files[i+1:]...)
			break
		}
	}
	s.files = append([]RecentFile{rec}, s.files...)
	if len(s.files) > maxRecentFiles {
		s.files = s.files[:maxRecentFiles]
	}
	s.scheduleSaveLocked()
	s.mu.Unlock()
}

// IncrementDownload increments the download counter for msgID.
func (s *Store) IncrementDownload(msgID int) {
	if s == nil || msgID <= 0 {
		return
	}
	s.mu.Lock()
	for i := range s.files {
		if s.files[i].MsgID == msgID {
			s.files[i].Downloads++
			s.scheduleSaveLocked()
			break
		}
	}
	s.mu.Unlock()
}

// DeleteFile removes msgID from recent file history.
func (s *Store) DeleteFile(msgID int) bool {
	if s == nil || msgID <= 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.files {
		if s.files[i].MsgID == msgID {
			s.files = append(s.files[:i], s.files[i+1:]...)
			s.scheduleSaveLocked()
			return true
		}
	}
	return false
}

// ListFiles returns a snapshot copy of tracked recent files (newest first).
func (s *Store) ListFiles() []RecentFile {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RecentFile, len(s.files))
	copy(out, s.files)
	return out
}

func (s *Store) scheduleSaveLocked() {
	if s.dataDir == "" {
		return
	}
	s.dirty = true
	if s.saving {
		return
	}
	s.saving = true
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.flushRecentFiles()
	}()
}

func (s *Store) flushRecentFiles() {
	s.mu.Lock()
	if !s.dirty {
		s.saving = false
		s.mu.Unlock()
		return
	}
	cp := make([]RecentFile, len(s.files))
	copy(cp, s.files)
	s.dirty = false
	s.saving = false
	dataDir := s.dataDir
	s.mu.Unlock()

	if dataDir == "" {
		return
	}
	_ = os.MkdirAll(dataDir, 0o700)
	data, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(dataDir, recentFileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, path)
	}
}
