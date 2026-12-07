package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tmdbBaseURL      = "https://api.themoviedb.org/3"
	tmdbPosterBase   = "https://image.tmdb.org/t/p/w500"
	tmdbBackdropBase = "https://image.tmdb.org/t/p/w1280"
	tmdbProfileBase  = "https://image.tmdb.org/t/p/w185"
)

// TMDBMetadata holds enriched artwork and metadata matched from TMDB.
type TMDBMetadata struct {
	TMDBID        int64
	MediaType     string // "movie" or "series"
	Title         string
	OriginalTitle string
	Year          int
	Overview      string
	Rating        float64
	Genres        string
	PosterURL     string
	BackdropURL   string
}

// TMDBCastMember captures top-billed cast info from TMDB credits.
type TMDBCastMember struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Character  string `json:"character"`
	ProfileURL string `json:"profile_url,omitempty"`
}

// TMDBExtras holds lazily fetched cast, YouTube trailer URL, and TMDB recommendations.
type TMDBExtras struct {
	Cast              []TMDBCastMember `json:"cast"`
	TrailerURL        string           `json:"trailer_url,omitempty"`
	RecommendationIDs []int64          `json:"-"`
}

// TMDBEpisode holds TMDB episode-level metadata & still URL for a TV series season.
type TMDBEpisode struct {
	Season     int
	Episode    int
	Name       string
	Overview   string
	AirDate    string
	StillURL   string
	RuntimeSec int
}

// TMDBClient queries The Movie Database (v3 API key or v4 Read Access Token) with in-memory caching.
type TMDBClient struct {
	baseURL     string
	httpClient  *http.Client
	mu          sync.RWMutex
	cache       map[string]*TMDBMetadata
	extrasCache map[string]*TMDBExtras
	seasonCache map[string][]TMDBEpisode
}

// NewTMDBClient constructs a TMDBClient ready for enrichment lookups.
func NewTMDBClient(baseURL string) *TMDBClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = tmdbBaseURL
	}
	return &TMDBClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: 6 * time.Second,
		},
		cache:       make(map[string]*TMDBMetadata),
		extrasCache: make(map[string]*TMDBExtras),
		seasonCache: make(map[string][]TMDBEpisode),
	}
}

// Search matches a parsed movie or TV series title against TMDB when apiKey is configured.
func (c *TMDBClient) Search(ctx context.Context, apiKey string, parsed ParsedMedia) (*TMDBMetadata, error) {
	apiKey = strings.TrimSpace(apiKey)
	if c == nil || apiKey == "" || strings.TrimSpace(parsed.Title) == "" || parsed.Title == "Untitled" {
		return nil, nil
	}

	cacheKey := fmt.Sprintf("%s:%s:%d", parsed.MediaType, parsed.NormalizedName, parsed.Year)
	c.mu.RLock()
	if hit, ok := c.cache[cacheKey]; ok {
		c.mu.RUnlock()
		return hit, nil
	}
	c.mu.RUnlock()

	resultRows, err := c.doSearch(ctx, apiKey, parsed.MediaType, parsed.Title, parsed.Year)
	if err != nil {
		return nil, err
	}
	if len(resultRows) == 0 && parsed.Year > 0 {
		// Retry without year filter only accepting exact normalized title matches (catches TBA/shifted release dates like 2026->2027).
		if noYearRows, yErr := c.doSearch(ctx, apiKey, parsed.MediaType, parsed.Title, 0); yErr == nil {
			for _, candidate := range noYearRows {
				cTitle := candidate.Title
				if parsed.MediaType == "series" && candidate.Name != "" {
					cTitle = candidate.Name
				}
				if NormalizeTitle(cTitle) == parsed.NormalizedName {
					resultRows = append(resultRows, candidate)
					break
				}
			}
		}
	}
	if len(resultRows) == 0 {
		c.mu.Lock()
		c.cache[cacheKey] = nil
		c.mu.Unlock()
		return nil, nil
	}

	best := resultRows[0]
	title := strings.TrimSpace(best.Title)
	orig := strings.TrimSpace(best.OriginalTitle)
	dateStr := strings.TrimSpace(best.ReleaseDate)
	if parsed.MediaType == "series" {
		if best.Name != "" {
			title = strings.TrimSpace(best.Name)
		}
		if best.OriginalName != "" {
			orig = strings.TrimSpace(best.OriginalName)
		}
		if best.FirstAirDate != "" {
			dateStr = strings.TrimSpace(best.FirstAirDate)
		}
	}
	year := parsed.Year
	if len(dateStr) >= 4 {
		if y, yErr := strconv.Atoi(dateStr[:4]); yErr == nil && y > 1900 {
			year = y
		}
	}

	var genres []string
	for _, gid := range best.GenreIDs {
		if gName, ok := tmdbGenres[gid]; ok {
			genres = append(genres, gName)
		}
	}

	var posterURL, backdropURL string
	if best.PosterPath != "" {
		posterURL = tmdbPosterBase + best.PosterPath
	}
	if best.BackdropPath != "" {
		backdropURL = tmdbBackdropBase + best.BackdropPath
	}

	out := &TMDBMetadata{
		TMDBID:        best.ID,
		MediaType:     parsed.MediaType,
		Title:         title,
		OriginalTitle: orig,
		Year:          year,
		Overview:      strings.TrimSpace(best.Overview),
		Rating:        best.VoteAverage,
		Genres:        strings.Join(genres, ", "),
		PosterURL:     posterURL,
		BackdropURL:   backdropURL,
	}

	c.mu.Lock()
	c.cache[cacheKey] = out
	c.mu.Unlock()
	return out, nil
}

type tmdbSearchResult struct {
	ID            int64   `json:"id"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title"`
	Name          string  `json:"name"`
	OriginalName  string  `json:"original_name"`
	Overview      string  `json:"overview"`
	ReleaseDate   string  `json:"release_date"`
	FirstAirDate  string  `json:"first_air_date"`
	VoteAverage   float64 `json:"vote_average"`
	GenreIDs      []int   `json:"genre_ids"`
	PosterPath    string  `json:"poster_path"`
	BackdropPath  string  `json:"backdrop_path"`
}

// FetchExtras loads cast, YouTube trailer URL, and TMDB recommendation IDs for a title.
func (c *TMDBClient) FetchExtras(ctx context.Context, apiKey, mediaType string, tmdbID int64) (*TMDBExtras, error) {
	apiKey = strings.TrimSpace(apiKey)
	if c == nil || apiKey == "" || tmdbID <= 0 {
		return nil, nil
	}
	key := fmt.Sprintf("%s:%d", mediaType, tmdbID)
	c.mu.RLock()
	if hit, ok := c.extrasCache[key]; ok {
		c.mu.RUnlock()
		return hit, nil
	}
	c.mu.RUnlock()

	kind := "movie"
	if mediaType == "series" {
		kind = "tv"
	}
	params := url.Values{}
	params.Set("language", "en-US")
	params.Set("append_to_response", "credits,videos,recommendations")

	var payload struct {
		Credits struct {
			Cast []struct {
				ID          int64  `json:"id"`
				Name        string `json:"name"`
				Character   string `json:"character"`
				ProfilePath string `json:"profile_path"`
			} `json:"cast"`
		} `json:"credits"`
		Videos struct {
			Results []struct {
				Key  string `json:"key"`
				Site string `json:"site"`
				Type string `json:"type"`
			} `json:"results"`
		} `json:"videos"`
		Recommendations struct {
			Results []struct {
				ID int64 `json:"id"`
			} `json:"results"`
		} `json:"recommendations"`
	}
	if err := c.getJSON(ctx, apiKey, fmt.Sprintf("/%s/%d", kind, tmdbID), params, &payload); err != nil {
		return nil, err
	}

	out := &TMDBExtras{
		Cast: make([]TMDBCastMember, 0, 10),
	}
	for i, cm := range payload.Credits.Cast {
		if i >= 10 {
			break
		}
		var profileURL string
		if cm.ProfilePath != "" {
			profileURL = tmdbProfileBase + cm.ProfilePath
		}
		out.Cast = append(out.Cast, TMDBCastMember{
			ID:         cm.ID,
			Name:       strings.TrimSpace(cm.Name),
			Character:  strings.TrimSpace(cm.Character),
			ProfileURL: profileURL,
		})
	}
	var fallbackTeaser string
	for _, v := range payload.Videos.Results {
		if !strings.EqualFold(v.Site, "YouTube") || strings.TrimSpace(v.Key) == "" {
			continue
		}
		if strings.EqualFold(v.Type, "Trailer") {
			out.TrailerURL = "https://www.youtube.com/watch?v=" + strings.TrimSpace(v.Key)
			break
		}
		if fallbackTeaser == "" && strings.EqualFold(v.Type, "Teaser") {
			fallbackTeaser = "https://www.youtube.com/watch?v=" + strings.TrimSpace(v.Key)
		}
	}
	if out.TrailerURL == "" {
		out.TrailerURL = fallbackTeaser
	}
	for i, rec := range payload.Recommendations.Results {
		if i >= 15 {
			break
		}
		if rec.ID > 0 {
			out.RecommendationIDs = append(out.RecommendationIDs, rec.ID)
		}
	}

	c.mu.Lock()
	c.extrasCache[key] = out
	c.mu.Unlock()
	return out, nil
}

// FetchSeasonDetails loads episode titles, synopses, runtimes, and still images for a TV season.
func (c *TMDBClient) FetchSeasonDetails(ctx context.Context, apiKey string, tvTMDBID int64, season int) ([]TMDBEpisode, error) {
	apiKey = strings.TrimSpace(apiKey)
	if c == nil || apiKey == "" || tvTMDBID <= 0 || season <= 0 {
		return nil, nil
	}
	key := fmt.Sprintf("tv:%d:s%d", tvTMDBID, season)
	c.mu.RLock()
	if hit, ok := c.seasonCache[key]; ok {
		c.mu.RUnlock()
		return hit, nil
	}
	c.mu.RUnlock()

	params := url.Values{}
	params.Set("language", "en-US")
	var payload struct {
		Episodes []struct {
			EpisodeNumber int    `json:"episode_number"`
			Name          string `json:"name"`
			Overview      string `json:"overview"`
			AirDate       string `json:"air_date"`
			StillPath     string `json:"still_path"`
			Runtime       int    `json:"runtime"`
		} `json:"episodes"`
	}
	if err := c.getJSON(ctx, apiKey, fmt.Sprintf("/tv/%d/season/%d", tvTMDBID, season), params, &payload); err != nil {
		return nil, err
	}

	out := make([]TMDBEpisode, 0, len(payload.Episodes))
	for _, ep := range payload.Episodes {
		if ep.EpisodeNumber <= 0 {
			continue
		}
		var stillURL string
		if ep.StillPath != "" {
			stillURL = tmdbPosterBase + ep.StillPath
		}
		out = append(out, TMDBEpisode{
			Season:     season,
			Episode:    ep.EpisodeNumber,
			Name:       strings.TrimSpace(ep.Name),
			Overview:   strings.TrimSpace(ep.Overview),
			AirDate:    strings.TrimSpace(ep.AirDate),
			StillURL:   stillURL,
			RuntimeSec: ep.Runtime * 60,
		})
	}

	c.mu.Lock()
	c.seasonCache[key] = out
	c.mu.Unlock()
	return out, nil
}

func (c *TMDBClient) doSearch(ctx context.Context, apiKey, mediaType, query string, year int) ([]tmdbSearchResult, error) {
	endpoint := "/search/movie"
	if mediaType == "series" {
		endpoint = "/search/tv"
	}
	params := url.Values{}
	params.Set("query", query)
	params.Set("include_adult", "false")
	params.Set("language", "en-US")
	if year > 0 {
		if mediaType == "series" {
			params.Set("first_air_date_year", strconv.Itoa(year))
		} else {
			params.Set("year", strconv.Itoa(year))
		}
	}

	var payload struct {
		Results []tmdbSearchResult `json:"results"`
	}
	if err := c.getJSON(ctx, apiKey, endpoint, params, &payload); err != nil {
		return nil, err
	}
	return payload.Results, nil
}

func (c *TMDBClient) getJSON(ctx context.Context, apiKey, endpoint string, params url.Values, dst any) error {
	if params == nil {
		params = url.Values{}
	}
	isBearer := strings.Count(apiKey, ".") == 2 || strings.HasPrefix(strings.ToLower(apiKey), "bearer ")
	if !isBearer {
		params.Set("api_key", apiKey)
	}

	reqURL := c.baseURL + endpoint
	if encoded := params.Encode(); encoded != "" {
		reqURL += "?" + encoded
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return err
	}
	if isBearer {
		tok := strings.TrimPrefix(apiKey, "Bearer ")
		tok = strings.TrimPrefix(tok, "bearer ")
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(tok))
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("tmdb status %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}

var tmdbGenres = map[int]string{
	28:    "Action",
	12:    "Adventure",
	16:    "Animation",
	35:    "Comedy",
	80:    "Crime",
	99:    "Documentary",
	18:    "Drama",
	10751: "Family",
	14:    "Fantasy",
	36:    "History",
	27:    "Horror",
	10402: "Music",
	9648:  "Mystery",
	10749: "Romance",
	878:   "Sci-Fi",
	10770: "TV Movie",
	53:    "Thriller",
	10752: "War",
	37:    "Western",
	10759: "Action & Adventure",
	10762: "Kids",
	10765: "Sci-Fi & Fantasy",
	10768: "War & Politics",
}
