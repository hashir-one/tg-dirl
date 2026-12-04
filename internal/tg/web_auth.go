package tg

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/tg"
)

const (
	webLoginTTL      = 5 * time.Minute
	maxActiveLogins  = 10
	webPromptTimeout = 30 * time.Second
)

// LoginState describes the current interactive Telegram MTProto web login state.
type LoginState struct {
	LoginID       string `json:"login_id"`
	Status        string `json:"status"` // "need_code", "need_password", "done", "error"
	Delivery      string `json:"delivery,omitempty"`
	UserID        int64  `json:"user_id,omitempty"`
	Name          string `json:"name,omitempty"`
	Username      string `json:"username,omitempty"`
	Premium       bool   `json:"premium,omitempty"`
	SessionString string `json:"session_string,omitempty"`
	Error         string `json:"error,omitempty"`
}

type channelAuth struct {
	phone    string
	codeCh   chan string
	pwCh     chan string
	promptCh chan LoginState
}

func (a *channelAuth) Phone(_ context.Context) (string, error) {
	return a.phone, nil
}

func (a *channelAuth) Code(ctx context.Context, sent *tg.AuthSentCode) (string, error) {
	delivery := "Telegram app / SMS"
	if sent != nil {
		switch sent.Type.(type) {
		case *tg.AuthSentCodeTypeApp:
			delivery = "Telegram app message"
		case *tg.AuthSentCodeTypeSMS:
			delivery = "SMS"
		case *tg.AuthSentCodeTypeCall:
			delivery = "Phone call"
		case *tg.AuthSentCodeTypeEmailCode:
			delivery = "Email"
		}
	}
	select {
	case a.promptCh <- LoginState{Status: "need_code", Delivery: delivery}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case code := <-a.codeCh:
		return strings.TrimSpace(code), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (a *channelAuth) Password(ctx context.Context) (string, error) {
	select {
	case a.promptCh <- LoginState{Status: "need_password"}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	select {
	case pw := <-a.pwCh:
		return pw, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (a *channelAuth) AcceptTermsOfService(_ context.Context, tos tg.HelpTermsOfService) error {
	return &auth.SignUpRequired{TermsOfService: tos}
}

func (a *channelAuth) SignUp(_ context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errors.New("account is not registered on Telegram; register via official client first")
}

type loginSession struct {
	id        string
	stage     string
	codeCh    chan string
	pwCh      chan string
	promptCh  chan LoginState
	cancel    context.CancelFunc
	expiresAt time.Time
	mu        sync.Mutex
}

// WebLoginManager coordinates multi-step Telegram OTP/2FA logins for generating USER_SESSION_STRING via HTTP Admin APIs.
type WebLoginManager struct {
	apiID   int
	apiHash string

	mu       sync.Mutex
	sessions map[string]*loginSession
}

// NewWebLoginManager creates a WebLoginManager bound to API_ID and API_HASH.
func NewWebLoginManager(apiID int, apiHash string) *WebLoginManager {
	return &WebLoginManager{
		apiID:    apiID,
		apiHash:  apiHash,
		sessions: make(map[string]*loginSession),
	}
}

// Start sends a Telegram OTP login code to phone and waits until Telegram prompts for the code.
func (m *WebLoginManager) Start(reqCtx context.Context, phone string) (LoginState, error) {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return LoginState{}, errors.New("phone number is required (e.g. +15551234567)")
	}
	if m.apiID <= 0 || strings.TrimSpace(m.apiHash) == "" {
		return LoginState{}, errors.New("API_ID and API_HASH are required")
	}

	var randBuf [12]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return LoginState{}, err
	}
	id := hex.EncodeToString(randBuf[:])

	flowCtx, cancel := context.WithTimeout(context.Background(), webLoginTTL)
	ls := &loginSession{
		id:        id,
		stage:     "starting",
		codeCh:    make(chan string, 1),
		pwCh:      make(chan string, 1),
		promptCh:  make(chan LoginState, 4),
		cancel:    cancel,
		expiresAt: time.Now().Add(webLoginTTL),
	}

	m.mu.Lock()
	m.cleanupExpiredLocked()
	if len(m.sessions) >= maxActiveLogins {
		m.mu.Unlock()
		cancel()
		return LoginState{}, errors.New("too many concurrent OTP logins in progress; try again in a minute")
	}
	m.sessions[id] = ls
	m.mu.Unlock()

	go m.runFlow(flowCtx, ls, phone)

	waitCtx, wCancel := context.WithTimeout(reqCtx, webPromptTimeout)
	defer wCancel()

	select {
	case st := <-ls.promptCh:
		st.LoginID = id
		if st.Status == "error" || st.Status == "done" {
			m.remove(id)
			return st, errors.New(st.Error)
		}
		ls.mu.Lock()
		ls.stage = st.Status
		ls.mu.Unlock()
		return st, nil
	case <-waitCtx.Done():
		m.remove(id)
		return LoginState{}, fmt.Errorf("timed out requesting Telegram code: %w", waitCtx.Err())
	}
}

// Submit submits either an OTP code or a 2FA cloud password for an active loginID.
func (m *WebLoginManager) Submit(reqCtx context.Context, loginID, code, password string) (LoginState, error) {
	m.mu.Lock()
	m.cleanupExpiredLocked()
	ls, ok := m.sessions[strings.TrimSpace(loginID)]
	m.mu.Unlock()
	if !ok {
		return LoginState{}, errors.New("login session expired or not found; start again")
	}

	ls.mu.Lock()
	stage := ls.stage
	switch stage {
	case "need_code":
		if strings.TrimSpace(code) == "" {
			ls.mu.Unlock()
			return LoginState{}, errors.New("OTP verification code is required")
		}
		select {
		case ls.codeCh <- strings.TrimSpace(code):
		default:
		}
		ls.stage = "verifying_code"
	case "need_password":
		if password == "" {
			ls.mu.Unlock()
			return LoginState{}, errors.New("2FA cloud password is required")
		}
		select {
		case ls.pwCh <- password:
		default:
		}
		ls.stage = "verifying_password"
	default:
		ls.mu.Unlock()
		return LoginState{}, fmt.Errorf("unexpected login stage %q", stage)
	}
	ls.mu.Unlock()

	waitCtx, cancel := context.WithTimeout(reqCtx, webPromptTimeout)
	defer cancel()

	select {
	case st := <-ls.promptCh:
		st.LoginID = ls.id
		if st.Status == "need_password" {
			ls.mu.Lock()
			ls.stage = "need_password"
			ls.mu.Unlock()
			return st, nil
		}
		m.remove(ls.id)
		if st.Status == "error" {
			return st, errors.New(st.Error)
		}
		return st, nil
	case <-waitCtx.Done():
		m.remove(ls.id)
		return LoginState{}, fmt.Errorf("verification timed out: %w", waitCtx.Err())
	}
}

// Cancel terminates a pending login session if still active.
func (m *WebLoginManager) Cancel(loginID string) {
	m.remove(strings.TrimSpace(loginID))
}

func (m *WebLoginManager) remove(id string) {
	m.mu.Lock()
	if ls, ok := m.sessions[id]; ok {
		delete(m.sessions, id)
		ls.cancel()
	}
	m.mu.Unlock()
}

func (m *WebLoginManager) cleanupExpiredLocked() {
	now := time.Now()
	for id, ls := range m.sessions {
		if now.After(ls.expiresAt) {
			delete(m.sessions, id)
			ls.cancel()
		}
	}
}

func (m *WebLoginManager) runFlow(ctx context.Context, ls *loginSession, phone string) {
	defer ls.cancel()

	storage := &session.StorageMemory{}
	client := telegram.NewClient(m.apiID, m.apiHash, telegram.Options{
		SessionStorage: storage,
		NoUpdates:      true,
		Resolver:       dcs.Plain(dcs.PlainOptions{Network: "tcp4"}),
		Device: telegram.DeviceConfig{
			DeviceModel:    "tg-dirl-worker",
			SystemVersion:  "Linux",
			AppVersion:     "1.0.0",
			SystemLangCode: "en",
			LangCode:       "en",
		},
	})

	authenticator := &channelAuth{
		phone:    phone,
		codeCh:   ls.codeCh,
		pwCh:     ls.pwCh,
		promptCh: ls.promptCh,
	}

	var result LoginState
	err := client.Run(ctx, func(ctx context.Context) error {
		flow := auth.NewFlow(authenticator, auth.SendCodeOptions{})
		if err := client.Auth().IfNecessary(ctx, flow); err != nil {
			return err
		}
		self, err := client.Self(ctx)
		if err != nil {
			return err
		}
		sessionStr, err := ExportSessionString(ctx, storage)
		if err != nil {
			return err
		}
		name := strings.TrimSpace(self.FirstName + " " + self.LastName)
		result = LoginState{
			Status:        "done",
			UserID:        self.ID,
			Name:          name,
			Username:      self.Username,
			Premium:       self.Premium,
			SessionString: sessionStr,
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			select {
			case ls.promptCh <- LoginState{Status: "error", Error: err.Error()}:
			default:
			}
		}
		return
	}

	select {
	case ls.promptCh <- result:
	default:
	}
}
