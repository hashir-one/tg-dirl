package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var ErrRangeNotSatisfiable = errors.New("requested range not satisfiable")

// ByteRange represents an inclusive byte range [Start, End] within a resource.
type ByteRange struct {
	Start int64
	End   int64
}

// Length returns the number of bytes covered by the range.
func (r ByteRange) Length() int64 {
	if r.End < r.Start {
		return 0
	}
	return (r.End - r.Start) + 1
}

// ParseRange parses an HTTP Range header (RFC 9110) for a file of size totalSize.
// For multi-range requests, hasRange returns false so the caller serves 200 OK per RFC 9110.
func ParseRange(header string, totalSize int64) (br ByteRange, hasRange bool, err error) {
	header = strings.TrimSpace(header)
	if header == "" {
		if totalSize == 0 {
			return ByteRange{Start: 0, End: -1}, false, nil
		}
		return ByteRange{Start: 0, End: totalSize - 1}, false, nil
	}

	const prefix = "bytes="
	if len(header) < len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return ByteRange{}, false, nil
	}

	spec := strings.TrimSpace(header[len(prefix):])
	if spec == "" {
		return ByteRange{}, false, ErrRangeNotSatisfiable
	}
	// Multiple comma-separated ranges: per RFC 9110 §14.1.2, servers may serve full 200 OK.
	if strings.ContainsRune(spec, ',') {
		if totalSize == 0 {
			return ByteRange{Start: 0, End: -1}, false, nil
		}
		return ByteRange{Start: 0, End: totalSize - 1}, false, nil
	}

	if totalSize <= 0 {
		return ByteRange{}, false, ErrRangeNotSatisfiable
	}

	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return ByteRange{}, false, ErrRangeNotSatisfiable
	}

	startStr := strings.TrimSpace(spec[:dash])
	endStr := strings.TrimSpace(spec[dash+1:])

	if startStr == "" {
		// Suffix byte range: bytes=-N
		if endStr == "" {
			return ByteRange{}, false, ErrRangeNotSatisfiable
		}
		suffixLen, parseErr := strconv.ParseInt(endStr, 10, 64)
		if parseErr != nil || suffixLen <= 0 {
			return ByteRange{}, false, ErrRangeNotSatisfiable
		}
		if suffixLen >= totalSize {
			return ByteRange{Start: 0, End: totalSize - 1}, true, nil
		}
		return ByteRange{Start: totalSize - suffixLen, End: totalSize - 1}, true, nil
	}

	start, parseErr := strconv.ParseInt(startStr, 10, 64)
	if parseErr != nil || start < 0 {
		return ByteRange{}, false, ErrRangeNotSatisfiable
	}
	if start >= totalSize {
		return ByteRange{}, false, ErrRangeNotSatisfiable
	}

	if endStr == "" {
		return ByteRange{Start: start, End: totalSize - 1}, true, nil
	}

	end, parseErr := strconv.ParseInt(endStr, 10, 64)
	if parseErr != nil || end < start {
		return ByteRange{}, false, ErrRangeNotSatisfiable
	}
	if end >= totalSize {
		end = totalSize - 1
	}

	return ByteRange{Start: start, End: end}, true, nil
}

// CheckIfRange evaluates RFC 9110 §13.1.5 If-Range precondition.
// Returns true if partial range delivery is allowed, or false to fall back to 200 OK.
func CheckIfRange(ifRange, etag string, modTime time.Time) bool {
	ifRange = strings.TrimSpace(ifRange)
	if ifRange == "" {
		return true
	}
	if strings.HasPrefix(ifRange, "W/") {
		return false
	}
	if strings.HasPrefix(ifRange, `"`) {
		return etag != "" && ifRange == etag
	}
	if modTime.IsZero() {
		return false
	}
	t, err := http.ParseTime(ifRange)
	if err != nil {
		return false
	}
	return modTime.UTC().Truncate(time.Second).Equal(t.UTC().Truncate(time.Second))
}

// MatchesIfNoneMatch returns true if the request ETag matches the resource ETag.
func MatchesIfNoneMatch(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" || etag == "" {
		return false
	}
	if header == "*" {
		return true
	}
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(part)
		tag = strings.TrimPrefix(tag, "W/")
		if tag == etag {
			return true
		}
	}
	return false
}
