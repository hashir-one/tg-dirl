package server

import (
	"testing"
	"time"
)

func TestParseRange64Bit(t *testing.T) {
	const size4GB int64 = 4_000_000_000

	tests := []struct {
		name     string
		header   string
		size     int64
		want     ByteRange
		hasRange bool
		wantErr  bool
	}{
		{
			name:     "empty header",
			header:   "",
			size:     size4GB,
			want:     ByteRange{Start: 0, End: size4GB - 1},
			hasRange: false,
		},
		{
			name:     "above 2gb explicit range",
			header:   "bytes=2500000000-3500000000",
			size:     size4GB,
			want:     ByteRange{Start: 2_500_000_000, End: 3_500_000_000},
			hasRange: true,
		},
		{
			name:     "open-ended past 2gb",
			header:   "bytes=2147483648-",
			size:     size4GB,
			want:     ByteRange{Start: 2_147_483_648, End: size4GB - 1},
			hasRange: true,
		},
		{
			name:     "end clamped to EOF",
			header:   "bytes=3999999000-9999999999",
			size:     size4GB,
			want:     ByteRange{Start: 3_999_999_000, End: size4GB - 1},
			hasRange: true,
		},
		{
			name:     "suffix range",
			header:   "bytes=-1048576",
			size:     size4GB,
			want:     ByteRange{Start: size4GB - 1048576, End: size4GB - 1},
			hasRange: true,
		},
		{
			name:    "start beyond EOF",
			header:  "bytes=4000000000-",
			size:    size4GB,
			wantErr: true,
		},
		{
			name:    "inverted range",
			header:  "bytes=200-100",
			size:    size4GB,
			wantErr: true,
		},
		{
			name:    "zero size file range rejected",
			header:  "bytes=0-0",
			size:    0,
			wantErr: true,
		},
		{
			name:     "multi-range falls back to full 200",
			header:   "bytes=0-10, 20-30",
			size:     1000,
			want:     ByteRange{Start: 0, End: 999},
			hasRange: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, hasRange, err := ParseRange(tc.header, tc.size)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got range=%+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if hasRange != tc.hasRange || got != tc.want {
				t.Fatalf("got (%+v, %v), want (%+v, %v)", got, hasRange, tc.want, tc.hasRange)
			}
		})
	}
}

func TestIfRangeAndIfNoneMatch(t *testing.T) {
	etag := `"tg-12-4000000000"`
	mod := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	if !CheckIfRange("", etag, mod) {
		t.Fatal("empty If-Range must allow range")
	}
	if !CheckIfRange(etag, etag, mod) {
		t.Fatal("matching strong ETag must allow range")
	}
	if CheckIfRange(`W/"tg-12-4000000000"`, etag, mod) {
		t.Fatal("weak ETag must be rejected in If-Range")
	}
	if !CheckIfRange(mod.Format("Mon, 02 Jan 2006 15:04:05 GMT"), etag, mod) {
		t.Fatal("matching HTTP-date must allow range")
	}
	if CheckIfRange(`"other"`, etag, mod) {
		t.Fatal("mismatched ETag must fall back to full 200")
	}

	if !MatchesIfNoneMatch(`"other", "tg-12-4000000000"`, etag) {
		t.Fatal("expected ETag list match")
	}
}
