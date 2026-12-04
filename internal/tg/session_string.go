package tg

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
)

const sessionEnvelopeVersion = 1

type sessionEnvelope struct {
	Version int           `json:"Version"`
	Data    *session.Data `json:"Data"`
}

// ImportSessionString decodes a base64-encoded gotd session string into an in-memory StorageMemory.
// Supports both enveloped ({Version, Data}) and bare session.Data JSON payloads.
func ImportSessionString(ctx context.Context, encoded string) (*session.StorageMemory, error) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return nil, errors.New("empty session string")
	}

	raw, err := decodeBase64Flexible(trimmed)
	if err != nil {
		return nil, fmt.Errorf("decode session string: %w", err)
	}

	var env sessionEnvelope
	if err := json.Unmarshal(raw, &env); err == nil && env.Data != nil && len(env.Data.AuthKey) > 0 {
		storage := &session.StorageMemory{}
		loader := session.Loader{Storage: storage}
		if err := loader.Save(ctx, env.Data); err != nil {
			return nil, fmt.Errorf("save decoded session: %w", err)
		}
		return storage, nil
	}

	var bare session.Data
	if err := json.Unmarshal(raw, &bare); err == nil && len(bare.AuthKey) > 0 {
		storage := &session.StorageMemory{}
		loader := session.Loader{Storage: storage}
		if err := loader.Save(ctx, &bare); err != nil {
			return nil, fmt.Errorf("save bare session: %w", err)
		}
		return storage, nil
	}

	return nil, errors.New("invalid session string payload: missing auth key")
}

// ExportSessionString serializes a session.Storage into a portable base64 string.
func ExportSessionString(ctx context.Context, storage session.Storage) (string, error) {
	loader := session.Loader{Storage: storage}
	data, err := loader.Load(ctx)
	if err != nil {
		return "", fmt.Errorf("load session for export: %w", err)
	}
	payload, err := json.Marshal(sessionEnvelope{
		Version: sessionEnvelopeVersion,
		Data:    data,
	})
	if err != nil {
		return "", fmt.Errorf("marshal session envelope: %w", err)
	}
	return base64.StdEncoding.EncodeToString(payload), nil
}

func decodeBase64Flexible(s string) ([]byte, error) {
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("not valid base64")
}

type terminalAuth struct {
	reader *bufio.Reader
	phone  string
}

func (a *terminalAuth) Phone(_ context.Context) (string, error) {
	if a.phone != "" {
		return a.phone, nil
	}
	fmt.Print("Enter phone number (e.g. +1234567890): ")
	line, err := a.reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	a.phone = strings.TrimSpace(line)
	return a.phone, nil
}

func (a *terminalAuth) Password(_ context.Context) (string, error) {
	fmt.Print("Enter 2FA cloud password: ")
	line, err := a.reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (a *terminalAuth) Code(_ context.Context, _ *tg.AuthSentCode) (string, error) {
	fmt.Print("Enter Telegram login code: ")
	line, err := a.reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (a *terminalAuth) AcceptTermsOfService(_ context.Context, tos tg.HelpTermsOfService) error {
	return &auth.SignUpRequired{TermsOfService: tos}
}

func (a *terminalAuth) SignUp(_ context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errors.New("account is not registered on Telegram; sign up via official client first")
}

// RunInteractiveLogin performs an interactive MTProto user login and returns a portable
// USER_SESSION_STRING suitable for >2 GB file streaming on Koyeb or Oracle VPS.
func RunInteractiveLogin(ctx context.Context, apiID int, apiHash string) (string, *tg.User, error) {
	storage := &session.StorageMemory{}
	client := telegram.NewClient(apiID, apiHash, telegram.Options{
		SessionStorage: storage,
		NoUpdates:      true,
		Device: telegram.DeviceConfig{
			DeviceModel:    "tg-dirl-worker",
			SystemVersion:  "Linux",
			AppVersion:     "1.0.0",
			SystemLangCode: "en",
			LangCode:       "en",
		},
	})

	var self *tg.User
	var sessionStr string

	err := client.Run(ctx, func(ctx context.Context) error {
		flow := auth.NewFlow(&terminalAuth{reader: bufio.NewReader(os.Stdin)}, auth.SendCodeOptions{})
		if err := client.Auth().IfNecessary(ctx, flow); err != nil {
			return err
		}
		var err error
		self, err = client.Self(ctx)
		if err != nil {
			return err
		}
		sessionStr, err = ExportSessionString(ctx, storage)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return sessionStr, self, nil
}
