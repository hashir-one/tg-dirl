package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"tg-dirl/internal/catalog"
	"tg-dirl/internal/config"
	tgcrypto "tg-dirl/internal/crypto"
	"tg-dirl/internal/db"
)

type fakeCatalogProvider struct {
	home       *db.CatalogHomeData
	detail     *db.CatalogTitleDetail
	thumbBytes []byte
	lastThumbCh int64
	sources    []db.CatalogSource
	lastProg   struct {
		userKey string
		titleID int64
		msgID   int
		posMs   int64
		durMs   int64
	}
}

func (f *fakeCatalogProvider) Home(_ context.Context, _ string) (*db.CatalogHomeData, error) {
	return f.home, nil
}

func (f *fakeCatalogProvider) HomeScoped(_ context.Context, _ string, _ bool) (*db.CatalogHomeData, error) {
	return f.home, nil
}

func (f *fakeCatalogProvider) Search(_ context.Context, q, _, _, _ string, _, _ int) ([]db.CatalogTitle, int, error) {
	var out []db.CatalogTitle
	for _, t := range f.home.Movies {
		if q == "" || strings.Contains(strings.ToLower(t.Title), strings.ToLower(q)) {
			out = append(out, t)
		}
	}
	return out, len(out), nil
}

func (f *fakeCatalogProvider) Detail(_ context.Context, titleID int64, _ string) (*db.CatalogTitleDetail, error) {
	if f.detail != nil && f.detail.Title.ID == titleID {
		return f.detail, nil
	}
	return nil, nil
}

func (f *fakeCatalogProvider) DetailWithExtras(_ context.Context, titleID int64, _ string) (*catalog.TitleExtras, error) {
	if f.detail != nil && f.detail.Title.ID == titleID {
		return &catalog.TitleExtras{
			Detail:     f.detail,
			TrailerURL: "https://www.youtube.com/watch?v=test",
			Cast:       []catalog.TMDBCastMember{{ID: 1, Name: "Robert Downey Jr.", Character: "Tony Stark"}},
		}, nil
	}
	return nil, nil
}

func (f *fakeCatalogProvider) SaveProgress(_ context.Context, userKey string, titleID int64, msgID int, positionMs, durationMs int64) error {
	f.lastProg.userKey = userKey
	f.lastProg.titleID = titleID
	f.lastProg.msgID = msgID
	f.lastProg.posMs = positionMs
	f.lastProg.durMs = durationMs
	return nil
}

func (f *fakeCatalogProvider) GetThumbBytes(ctx context.Context, msgID int) (string, []byte, error) {
	return f.GetThumbBytesInChannel(ctx, 0, msgID)
}

func (f *fakeCatalogProvider) GetThumbBytesInChannel(_ context.Context, channelID int64, _ int) (string, []byte, error) {
	f.lastThumbCh = channelID
	return "", f.thumbBytes, nil
}

func (f *fakeCatalogProvider) SyncChannelHistory(_ context.Context, _ bool) (catalog.SyncSummary, error) {
	return catalog.SyncSummary{Scanned: 100, Indexed: 12, Duplicates: 2, MaxMsgID: 42}, nil
}

func (f *fakeCatalogProvider) AddSourceChannel(_ context.Context, rawRef string) (db.CatalogSource, error) {
	src := db.CatalogSource{SourceID: int64(len(f.sources) + 1), ChannelRef: rawRef, ChannelID: 100550258, Title: "550k Archive", Enabled: true, Status: "scanning", MaxMsgID: 550258, ScanCursor: 550258}
	f.sources = append(f.sources, src)
	return src, nil
}

func (f *fakeCatalogProvider) ListSourceChannels(context.Context) ([]db.CatalogSource, int64, error) {
	return append([]db.CatalogSource(nil), f.sources...), 12, nil
}

func (f *fakeCatalogProvider) RemoveSourceChannel(_ context.Context, sourceID int64) error {
	var next []db.CatalogSource
	for _, s := range f.sources {
		if s.SourceID != sourceID {
			next = append(next, s)
		}
	}
	f.sources = next
	return nil
}

func (f *fakeCatalogProvider) StartSourceSync(int64) error { return nil }
func (f *fakeCatalogProvider) PauseSourceSync(int64) error { return nil }

type memAppUserDB struct {
	mu       sync.Mutex
	nextPID  int64
	profiles map[string][]db.UserProfile
	pinHash  map[int64]string
	watchlist map[string]map[int64]bool
	users    map[string]struct {
		display  string
		hash     string
		disabled bool
	}
}

func (m *memAppUserDB) RegisterAppUser(_ context.Context, username, displayName, passwordHash string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.users == nil {
		m.users = make(map[string]struct {
			display  string
			hash     string
			disabled bool
		})
	}
	u := strings.ToLower(strings.TrimSpace(username))
	if _, exists := m.users[u]; exists {
		return "", db.ErrAppUserExists
	}
	m.users[u] = struct {
		display  string
		hash     string
		disabled bool
	}{display: displayName, hash: passwordHash}
	return "user:" + u, nil
}

func (m *memAppUserDB) AuthenticateAppUser(_ context.Context, username, password string, verify func(pw, encoded string) bool) (string, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := strings.ToLower(strings.TrimSpace(username))
	rec, ok := m.users[u]
	if !ok {
		return "", "", false, nil
	}
	if !verify(password, rec.hash) {
		return "", "", true, http.ErrAbortHandler
	}
	if rec.disabled {
		return "", "", true, db.ErrAppUserDisabled
	}
	return "user:" + u, rec.display, true, nil
}

func (m *memAppUserDB) ListAppUsers(context.Context) ([]db.AppUserRecord, error) { return nil, nil }
func (m *memAppUserDB) SetAppUserDisabled(_ context.Context, username string, disabled bool) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := strings.ToLower(strings.TrimSpace(username))
	rec, ok := m.users[u]
	if !ok {
		return false, nil
	}
	rec.disabled = disabled
	m.users[u] = rec
	return true, nil
}

func (m *memAppUserDB) EnsureDefaultProfile(_ context.Context, ownerUserKey, defaultName string) ([]db.UserProfile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.profiles == nil {
		m.profiles = make(map[string][]db.UserProfile)
	}
	if len(m.profiles[ownerUserKey]) == 0 {
		m.nextPID++
		name := defaultName
		if name == "" {
			name = strings.TrimPrefix(strings.TrimPrefix(ownerUserKey, "user:"), "app:")
		}
		if name == "" {
			name = "Main"
		}
		m.profiles[ownerUserKey] = []db.UserProfile{{
			ID:           m.nextPID,
			OwnerUserKey: ownerUserKey,
			Name:         name,
			AvatarID:     "gold_crown",
			IsDefault:    true,
		}}
	}
	return append([]db.UserProfile(nil), m.profiles[ownerUserKey]...), nil
}

func (m *memAppUserDB) ListProfiles(ctx context.Context, ownerUserKey string) ([]db.UserProfile, error) {
	return m.EnsureDefaultProfile(ctx, ownerUserKey, "")
}

func (m *memAppUserDB) ResolveEffectiveUserKey(_ context.Context, ownerUserKey string, profileID int64) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.profiles[ownerUserKey] {
		if p.ID == profileID {
			if p.IsDefault {
				return ownerUserKey, p.IsKids, nil
			}
			return ownerUserKey + fmt.Sprintf("#p%d", profileID), p.IsKids, nil
		}
	}
	return ownerUserKey, false, nil
}

func (m *memAppUserDB) CreateProfile(ctx context.Context, ownerUserKey, name, avatarID, pinHash string, isKids bool) (db.UserProfile, error) {
	_, _ = m.EnsureDefaultProfile(ctx, ownerUserKey, "")
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextPID++
	if m.pinHash == nil {
		m.pinHash = make(map[int64]string)
	}
	p := db.UserProfile{
		ID:           m.nextPID,
		OwnerUserKey: ownerUserKey,
		Name:         name,
		AvatarID:     avatarID,
		HasPIN:       pinHash != "",
		IsKids:       isKids,
	}
	m.pinHash[p.ID] = pinHash
	m.profiles[ownerUserKey] = append(m.profiles[ownerUserKey], p)
	return p, nil
}

func (m *memAppUserDB) UpdateProfile(_ context.Context, ownerUserKey string, profileID int64, name, avatarID, pinHash *string, clearPIN bool, isKids *bool) (db.UserProfile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.profiles[ownerUserKey]
	for i := range list {
		if list[i].ID == profileID {
			if name != nil {
				list[i].Name = *name
			}
			if avatarID != nil {
				list[i].AvatarID = *avatarID
			}
			if clearPIN {
				m.pinHash[profileID] = ""
				list[i].HasPIN = false
			} else if pinHash != nil {
				m.pinHash[profileID] = *pinHash
				list[i].HasPIN = *pinHash != ""
			}
			if isKids != nil && !list[i].IsDefault {
				list[i].IsKids = *isKids
			}
			m.profiles[ownerUserKey] = list
			return list[i], nil
		}
	}
	return db.UserProfile{}, http.ErrAbortHandler
}

func (m *memAppUserDB) DeleteProfile(_ context.Context, ownerUserKey string, profileID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.profiles[ownerUserKey]
	for i, p := range list {
		if p.ID == profileID {
			if p.IsDefault {
				return http.ErrAbortHandler
			}
			m.profiles[ownerUserKey] = append(list[:i], list[i+1:]...)
			return nil
		}
	}
	return nil
}

func (m *memAppUserDB) VerifyProfilePIN(_ context.Context, _ string, profileID int64, pin string, verifyFn func(pw, encoded string) bool) (bool, error) {
	m.mu.Lock()
	h := m.pinHash[profileID]
	m.mu.Unlock()
	if h == "" {
		return true, nil
	}
	return verifyFn(pin, h), nil
}

func (m *memAppUserDB) SetAppUserPassword(_ context.Context, ownerUserKey, newHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := strings.TrimPrefix(ownerUserKey, "user:")
	rec, ok := m.users[u]
	if !ok {
		return http.ErrAbortHandler
	}
	rec.hash = newHash
	m.users[u] = rec
	return nil
}

func (m *memAppUserDB) SetWatchlist(_ context.Context, userKey string, titleID int64, add bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.watchlist == nil {
		m.watchlist = make(map[string]map[int64]bool)
	}
	if m.watchlist[userKey] == nil {
		m.watchlist[userKey] = make(map[int64]bool)
	}
	m.watchlist[userKey][titleID] = add
	return nil
}

func (m *memAppUserDB) DeleteWatchProgress(context.Context, string, int64) error {
	return nil
}

func TestAppCatalogEndpointsAndAuth(t *testing.T) {
	cfg := &config.Config{
		Port:            "0",
		BaseURL:         "https://oracle.hxdev.in",
		BrandName:       "AuroraFlix",
		AdminUser:       "admin",
		AdminPassword:   "secret-password",
		AppAccessKey:    "pin-2026",
		EnableAppSignup: true,
	}
	signer := tgcrypto.NewSigner([]byte("0123456789abcdef0123456789abcdef"))
	srv := NewServerWithStreamer(cfg, zap.NewNop(), signer, fakeMetaLookup{}, &fakeRangeStreamer{}, func() bool { return true })
	appDB := &memAppUserDB{}
	srv.AttachAppDB(appDB)

	ironMan := db.CatalogTitle{
		ID:               7,
		CanonicalKey:     "tmdb:movie:1726",
		MediaType:        "movie",
		Title:            "Iron Man",
		Year:             2008,
		Overview:         "Armored superhero origin.",
		Rating:           7.6,
		Genres:           "Action, Sci-Fi",
		ThumbMsgID:       42,
		FileCount:        2,
		BestMsgID:        42,
		BestFileName:     "Iron.Man.2008.1080p.BluRay.x265.mkv",
		BestQualityLabel: "1080p • BluRay x265",
		BestSize:         2_800_000_000,
	}
	fakeCat := &fakeCatalogProvider{
		home: &db.CatalogHomeData{
			Featured:         &ironMan,
			ContinueWatching: []db.CatalogTitle{},
			RecentlyAdded:    []db.CatalogTitle{ironMan},
			Movies:           []db.CatalogTitle{ironMan},
			Series:           []db.CatalogTitle{},
			Genres:           []string{"Action", "Sci-Fi"},
		},
		detail: &db.CatalogTitleDetail{
			Title: ironMan,
			Files: []db.CatalogFile{
				{
					MsgID:        42,
					TitleID:      7,
					FileName:     "Iron.Man.2008.1080p.BluRay.x265.mkv",
					Size:         2_800_000_000,
					MimeType:     "video/x-matroska",
					Resolution:   "1080p",
					QualityLabel: "1080p • BluRay x265",
					HasTGThumb:   true,
					CreatedAt:    time.Now().UTC(),
				},
			},
		},
		thumbBytes: []byte{0xff, 0xd8, 0xff, 0xd9},
	}
	srv.AttachCatalog(fakeCat)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Unauthenticated /api/app/home rejected
	unauthResp, err := ts.Client().Get(ts.URL + "/api/app/home")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauthResp.StatusCode)
	}

	// 2. Wrong password rejected
	badResp, _ := ts.Client().Post(ts.URL+"/api/app/login", "application/json", strings.NewReader(`{"password":"wrong"}`))
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", badResp.StatusCode)
	}

	// 3. Valid APP_ACCESS_KEY returns long-lived token
	loginResp, err := ts.Client().Post(ts.URL+"/api/app/login", "application/json", strings.NewReader(`{"password":"pin-2026"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", loginResp.StatusCode)
	}
	var loginData struct {
		OK    bool   `json:"ok"`
		Token string `json:"token"`
	}
	if err := json.NewDecoder(loginResp.Body).Decode(&loginData); err != nil || !loginData.OK || loginData.Token == "" {
		t.Fatalf("unexpected login response: %+v err=%v", loginData, err)
	}

	// 4. Home feed returns Featured & Thumb fallback URL
	homeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/app/home", nil)
	homeReq.Header.Set("Authorization", "Bearer "+loginData.Token)
	homeResp, err := ts.Client().Do(homeReq)
	if err != nil {
		t.Fatal(err)
	}
	defer homeResp.Body.Close()
	var homeDTO catalogHomeDTO
	if err := json.NewDecoder(homeResp.Body).Decode(&homeDTO); err != nil {
		t.Fatal(err)
	}
	if homeDTO.Featured == nil || homeDTO.Featured.Title != "Iron Man" || !strings.Contains(homeDTO.Featured.PosterURL, "/api/app/thumb/42?token=") {
		t.Fatalf("unexpected homeDTO featured: %+v", homeDTO.Featured)
	}

	// 5. Title detail returns signed /stream/ and /dl/ URLs
	detReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/app/title/7", nil)
	detReq.Header.Set("Authorization", "Bearer "+loginData.Token)
	detResp, err := ts.Client().Do(detReq)
	if err != nil {
		t.Fatal(err)
	}
	defer detResp.Body.Close()
	var detPayload struct {
		Title catalogTitleDTO  `json:"title"`
		Files []catalogFileDTO `json:"files"`
	}
	if err := json.NewDecoder(detResp.Body).Decode(&detPayload); err != nil {
		t.Fatal(err)
	}
	if len(detPayload.Files) != 1 || !strings.Contains(detPayload.Files[0].StreamURL, "/stream/") {
		t.Fatalf("unexpected detail files: %+v", detPayload.Files)
	}

	// 6. Thumbnail endpoint serves cached JPEG with ?token= query authentication
	thumbResp, err := ts.Client().Get(ts.URL + "/api/app/thumb/42?token=" + loginData.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer thumbResp.Body.Close()
	if thumbResp.StatusCode != http.StatusOK || thumbResp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("unexpected thumb response status=%d ct=%s", thumbResp.StatusCode, thumbResp.Header.Get("Content-Type"))
	}

	// 7. Save progress
	progBody := bytes.NewBufferString(`{"title_id":7,"msg_id":42,"position_ms":125000,"duration_ms":7560000}`)
	progReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/app/progress", progBody)
	progReq.Header.Set("Authorization", "Bearer "+loginData.Token)
	progReq.Header.Set("Content-Type", "application/json")
	progResp, err := ts.Client().Do(progReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = progResp.Body.Close()
	if progResp.StatusCode != http.StatusOK || fakeCat.lastProg.posMs != 125000 {
		t.Fatalf("progress save failed: status=%d last=%+v", progResp.StatusCode, fakeCat.lastProg)
	}

	// 8. Self-register watch-only app user via /api/app/register and confirm zero Admin Panel access
	regResp, err := ts.Client().Post(ts.URL+"/api/app/register", "application/json", strings.NewReader(`{"username":"viewer1","display_name":"Viewer One","password":"watchonly99"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer regResp.Body.Close()
	if regResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 register, got %d", regResp.StatusCode)
	}
	var regData struct {
		OK    bool   `json:"ok"`
		Token string `json:"token"`
		User  string `json:"user"`
	}
	if err := json.NewDecoder(regResp.Body).Decode(&regData); err != nil || !regData.OK || regData.User != "user:viewer1" {
		t.Fatalf("unexpected register response: %+v err=%v", regData, err)
	}

	// Viewer token works on /api/app/home
	vHomeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/app/home", nil)
	vHomeReq.Header.Set("Authorization", "Bearer "+regData.Token)
	vHomeResp, _ := ts.Client().Do(vHomeReq)
	_ = vHomeResp.Body.Close()
	if vHomeResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 /api/app/home for viewer user, got %d", vHomeResp.StatusCode)
	}

	// Viewer token MUST NOT unlock admin panel and legacy /admin returns 404.
	legacyReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/admin/api/overview", nil)
	legacyResp, _ := ts.Client().Do(legacyReq)
	_ = legacyResp.Body.Close()
	if legacyResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on moved /admin/api/overview, got %d", legacyResp.StatusCode)
	}

	adminReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/ops/api/overview", nil)
	adminReq.AddCookie(&http.Cookie{Name: adminCookieName, Value: regData.Token})
	adminResp, _ := ts.Client().Do(adminReq)
	_ = adminResp.Body.Close()
	if adminResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("security failure: app token allowed on /ops/api/overview (%d)", adminResp.StatusCode)
	}

	// Login works for newly registered viewer account
	vLoginResp, _ := ts.Client().Post(ts.URL+"/api/app/login", "application/json", strings.NewReader(`{"username":"viewer1","password":"watchonly99"}`))
	_ = vLoginResp.Body.Close()
	if vLoginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login for registered viewer, got %d", vLoginResp.StatusCode)
	}

	// 9. Profiles, PIN lock, My List toggle, and viewer password change
	profReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/app/profiles", nil)
	profReq.Header.Set("Authorization", "Bearer "+regData.Token)
	profResp, err := ts.Client().Do(profReq)
	if err != nil {
		t.Fatal(err)
	}
	defer profResp.Body.Close()
	var profPayload struct {
		Profiles          []db.UserProfile `json:"profiles"`
		CanChangePassword bool             `json:"can_change_password"`
	}
	if err := json.NewDecoder(profResp.Body).Decode(&profPayload); err != nil || len(profPayload.Profiles) != 1 || !profPayload.CanChangePassword {
		t.Fatalf("unexpected profiles payload: %+v err=%v", profPayload, err)
	}

	newProfReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/app/profiles", strings.NewReader(`{"name":"Kids","avatar_id":"mint_leaf","pin":"1234","is_kids":true}`))
	newProfReq.Header.Set("Authorization", "Bearer "+regData.Token)
	newProfResp, _ := ts.Client().Do(newProfReq)
	if newProfResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 create profile, got %d", newProfResp.StatusCode)
	}
	var newProfBody struct {
		OK      bool           `json:"ok"`
		Profile db.UserProfile `json:"profile"`
	}
	_ = json.NewDecoder(newProfResp.Body).Decode(&newProfBody)
	_ = newProfResp.Body.Close()

	pinReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/app/profiles/%d/verify-pin", ts.URL, newProfBody.Profile.ID), strings.NewReader(`{"pin":"1234"}`))
	pinReq.Header.Set("Authorization", "Bearer "+regData.Token)
	pinResp, _ := ts.Client().Do(pinReq)
	_ = pinResp.Body.Close()
	if pinResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 verify PIN, got %d", pinResp.StatusCode)
	}

	wlReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/app/watchlist/7", nil)
	wlReq.Header.Set("Authorization", "Bearer "+regData.Token)
	wlReq.Header.Set("X-Profile-Id", fmt.Sprintf("%d", newProfBody.Profile.ID))
	wlResp, _ := ts.Client().Do(wlReq)
	_ = wlResp.Body.Close()
	if wlResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 watchlist toggle, got %d", wlResp.StatusCode)
	}
	scopedKey := fmt.Sprintf("user:viewer1#p%d", newProfBody.Profile.ID)
	if !appDB.watchlist[scopedKey][7] {
		t.Fatalf("expected watchlist scoped to %s, got %+v", scopedKey, appDB.watchlist)
	}

	pwReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/app/password", strings.NewReader(`{"current_password":"watchonly99","new_password":"newpass2026"}`))
	pwReq.Header.Set("Authorization", "Bearer "+regData.Token)
	pwResp, _ := ts.Client().Do(pwReq)
	_ = pwResp.Body.Close()
	if pwResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 change password, got %d", pwResp.StatusCode)
	}

	// 10. Multi-channel v5 archive URLs, ?ch= thumb routing, and /admin/api/catalog/sources endpoints.
	fakeCat.detail = &db.CatalogTitleDetail{
		Title: db.CatalogTitle{
			ID: 88, Title: "Archive Epic", MediaType: "movie", Year: 2024,
			BestChannelID: 100550258, BestMsgID: 550258, BestFileName: "Archive.Epic.2024.1080p.mkv",
		},
		Files: []db.CatalogFile{{
			ChannelID: 100550258, MsgID: 550258, TitleID: 88, FileName: "Archive.Epic.2024.1080p.mkv",
			Resolution: "1080p", QualityLabel: "1080p WEB", HasTGThumb: true,
		}},
	}
	archDetReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/app/title/88", nil)
	archDetReq.Header.Set("Authorization", "Bearer "+regData.Token)
	archDetResp, err := ts.Client().Do(archDetReq)
	if err != nil {
		t.Fatal(err)
	}
	var archPayload struct {
		Title struct {
			BestStreamURL string `json:"best_stream_url"`
			ThumbURL      string `json:"thumb_url"`
		} `json:"title"`
	}
	_ = json.NewDecoder(archDetResp.Body).Decode(&archPayload)
	_ = archDetResp.Body.Close()
	if !strings.Contains(archPayload.Title.ThumbURL, "ch=100550258") {
		t.Fatalf("expected archive thumb URL to carry ch=100550258, got %q", archPayload.Title.ThumbURL)
	}
	parts := strings.Split(archPayload.Title.BestStreamURL, "/stream/")
	if len(parts) != 2 {
		t.Fatalf("unexpected best_stream_url: %s", archPayload.Title.BestStreamURL)
	}
	streamTok := strings.Split(parts[1], "/")[0]
	chID, mID, vErr := signer.VerifyWithChannel(streamTok)
	if vErr != nil || chID != 100550258 || mID != 550258 {
		t.Fatalf("expected v5 token (100550258, 550258), got ch=%d msg=%d err=%v", chID, mID, vErr)
	}

	thChReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/app/thumb/550258?ch=100550258", nil)
	thChReq.Header.Set("Authorization", "Bearer "+regData.Token)
	thChResp, _ := ts.Client().Do(thChReq)
	_ = thChResp.Body.Close()
	if thChResp.StatusCode != http.StatusOK || fakeCat.lastThumbCh != 100550258 {
		t.Fatalf("expected archive thumb ch=100550258 hit, status=%d gotCh=%d", thChResp.StatusCode, fakeCat.lastThumbCh)
	}

	adminSessTok, _ := signer.SignAdminSession("admin:admin", time.Hour)
	addSrcReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/ops/api/catalog/sources", strings.NewReader(`{"channel":"-100550258"}`))
	addSrcReq.AddCookie(&http.Cookie{Name: adminCookieName, Value: adminSessTok})
	addSrcResp, _ := ts.Client().Do(addSrcReq)
	_ = addSrcResp.Body.Close()
	if addSrcResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 adding archive source, got %d", addSrcResp.StatusCode)
	}

	listSrcReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/ops/api/catalog/sources", nil)
	listSrcReq.AddCookie(&http.Cookie{Name: adminCookieName, Value: adminSessTok})
	listSrcResp, _ := ts.Client().Do(listSrcReq)
	var srcBody struct {
		Sources     []db.CatalogSource `json:"sources"`
		TMDBPending int64              `json:"tmdb_pending"`
	}
	_ = json.NewDecoder(listSrcResp.Body).Decode(&srcBody)
	_ = listSrcResp.Body.Close()
	if len(srcBody.Sources) != 1 || srcBody.TMDBPending != 12 {
		t.Fatalf("unexpected catalog sources list payload: %+v", srcBody)
	}
}
