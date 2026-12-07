package catalog

import "testing"

func TestParseMediaCrossUserSameMovieRanking(t *testing.T) {
	u1 := ParseMedia("Iron.Man.2008.1080p.BluRay.x265.10bit.AAC5.1-[YTS.MX].mkv", "", 1920, 1080, 7560)
	u2 := ParseMedia("Iron Man (2008) 1080p WEB-DL H264-Pahe.mp4", "", 1920, 1080, 7560)
	u3 := ParseMedia("Iron.Man.2008.720p.BluRay.x264.mkv", "", 1280, 720, 7560)
	trailer := ParseMedia("Iron.Man.2008.1080p.BluRay.Trailer.mkv", "", 1920, 1080, 145)

	if u1.MediaType != "movie" || u1.Title != "Iron Man" || u1.Year != 2008 {
		t.Fatalf("unexpected u1 parse: %+v", u1)
	}
	if u2.MediaType != "movie" || u2.Title != "Iron Man" || u2.Year != 2008 {
		t.Fatalf("unexpected u2 parse: %+v", u2)
	}
	if u1.CanonicalKey != u2.CanonicalKey || u1.CanonicalKey != u3.CanonicalKey {
		t.Fatalf("expected identical canonical keys for same movie across encodes/resolutions, got u1=%q u2=%q u3=%q",
			u1.CanonicalKey, u2.CanonicalKey, u3.CanonicalKey)
	}
	if u1.Resolution != "1080p" || u2.Resolution != "1080p" || u3.Resolution != "720p" {
		t.Fatalf("unexpected resolutions: u1=%q u2=%q u3=%q", u1.Resolution, u2.Resolution, u3.Resolution)
	}
	if u1.QualityScore <= u2.QualityScore {
		t.Fatalf("expected BluRay x265 10bit (%d) to outrank WEB-DL x264 (%d)", u1.QualityScore, u2.QualityScore)
	}
	if !trailer.IsSample || trailer.QualityScore >= u2.QualityScore {
		t.Fatalf("expected trailer to be flagged IsSample with heavily penalized score: %+v", trailer)
	}
}

func TestParseMediaSeriesAndNumericTitles(t *testing.T) {
	ep := ParseMedia("Breaking.Bad.S02E09.720p.NF.WEB-DL.DDP5.1.H264.mkv", "", 1280, 720, 2800)
	if ep.MediaType != "series" || ep.Title != "Breaking Bad" || ep.Season != 2 || ep.Episode != 9 || ep.Resolution != "720p" {
		t.Fatalf("unexpected series parse: %+v", ep)
	}

	br := ParseMedia("Blade.Runner.2049.2017.2160p.UHD.BluRay.x265.10bit.HDR.mkv", "", 3840, 2160, 9800)
	if br.Title != "Blade Runner 2049" || br.Year != 2017 || br.Resolution != "2160p" {
		t.Fatalf("unexpected numeric title parse: %+v", br)
	}

	m2012 := ParseMedia("2012.2009.1080p.BluRay.x264.mkv", "", 1920, 1080, 9400)
	if m2012.Title != "2012" || m2012.Year != 2009 {
		t.Fatalf("unexpected 2012 movie parse: %+v", m2012)
	}

	anime := ParseMedia("[SubsPlease] Solo Leveling - 12 (1080p) [F1A2B3C4].mkv", "", 1920, 1080, 1440)
	if anime.MediaType != "series" || anime.Title != "Solo Leveling" || anime.Season != 1 || anime.Episode != 12 {
		t.Fatalf("unexpected anime parse: %+v", anime)
	}

	epWord := ParseMedia("Stranger.Things.Season.02.Episode.04.1080p.WEB-DL.mkv", "", 1920, 1080, 3100)
	if epWord.MediaType != "series" || epWord.Title != "Stranger Things" || epWord.Season != 2 || epWord.Episode != 4 {
		t.Fatalf("unexpected Season X Episode Y parse: %+v", epWord)
	}

	sEpJoined := ParseMedia("Dark.S01EP05.1080p.BluRay.x265.mkv", "", 1920, 1080, 3200)
	if sEpJoined.MediaType != "series" || sEpJoined.Title != "Dark" || sEpJoined.Season != 1 || sEpJoined.Episode != 5 {
		t.Fatalf("unexpected S01EP05 parse: %+v", sEpJoined)
	}

	capSeason := ParseMedia("The.Bear.Ep.03.1080p.mkv", "Season 2 complete", 1920, 1080, 1800)
	if capSeason.MediaType != "series" || capSeason.Title != "The Bear" || capSeason.Season != 2 || capSeason.Episode != 3 {
		t.Fatalf("unexpected caption-season parse: %+v", capSeason)
	}
}

func TestSubtitleParsing(t *testing.T) {
	if !IsSubtitleMedia("Dark.S01E01.en.srt") || !IsSubtitleMedia("Movie.VTT") || IsSubtitleMedia("movie.mp4") {
		t.Fatal("unexpected IsSubtitleMedia result")
	}
	lang, s, e, norm := ExtractSubtitleMeta("Dark.S01E05.English.srt")
	if lang != "en" || s != 1 || e != 5 || norm != "dark" {
		t.Fatalf("unexpected ExtractSubtitleMeta: lang=%q s=%d e=%d norm=%q", lang, s, e, norm)
	}
	lang2, s2, e2, norm2 := ExtractSubtitleMeta("Kaduva.2022.ml.vtt")
	if lang2 != "ml" || s2 != 0 || e2 != 0 || norm2 != "kaduva" {
		t.Fatalf("unexpected movie subtitle meta: lang=%q s=%d e=%d norm=%q", lang2, s2, e2, norm2)
	}
}

func TestIsVideoMedia(t *testing.T) {
	if !IsVideoMedia("video/x-matroska", "movie.bin") {
		t.Fatal("expected video/x-matroska to be video")
	}
	if !IsVideoMedia("application/octet-stream", "Movie.2024.1080p.mkv") {
		t.Fatal("expected .mkv octet-stream to be video")
	}
	if IsVideoMedia("image/jpeg", "photo_12.jpg") {
		t.Fatal("expected image/jpeg not to be video")
	}
	if IsVideoMedia("application/vnd.android.package-archive", "app.apk") {
		t.Fatal("expected .apk not to be video")
	}
}
