// Command addbots promotes your AuroraPlay primary + MULTI_TOKENS worker bots
// as Admins in any private Telegram channel in one command.
//
// First run prompts once for your Telegram phone number, login OTP (and optional 2FA password)
// and saves an encrypted local session in your OS user config directory so subsequent channels
// require only `-channel -100...`.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

var reBotToken = regexp.MustCompile(`^\d{5,}:[A-Za-z0-9_-]{20,}$`)

type configOpts struct {
	apiID        int
	apiHash      string
	channelRef   string
	botsArg      string
	tokensArg    string
	tokensFile   string
	envFiles     string
	sessionPath  string
	phone        string
	delay        time.Duration
	listChannels bool
	statsOnly    bool
	dryRun       bool
}

func defaultSessionPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	primary := filepath.Join(dir, "auroraplay", "addbots.session.json")
	if _, statErr := os.Stat(primary); statErr == nil {
		return primary
	}
	legacy := filepath.Join(dir, "auroraflix", "addbots.session.json")
	if _, statErr := os.Stat(legacy); statErr == nil {
		return legacy
	}
	return primary
}

func main() {
	var opts configOpts
	flag.IntVar(&opts.apiID, "api-id", 0, "Telegram API_ID (defaults to API_ID from environment or .env)")
	flag.StringVar(&opts.apiHash, "api-hash", "", "Telegram API_HASH (defaults to API_HASH from environment or .env)")
	flag.StringVar(&opts.channelRef, "channel", "", "Target private channel ID (-100...), @username, or invite link (t.me/+...)")
	flag.StringVar(&opts.botsArg, "bots", "", "Comma-separated bot @usernames (e.g. @aurorafiles_bot,@worker2)")
	flag.StringVar(&opts.tokensArg, "tokens", "", "Comma-separated bot tokens (optional; usernames resolved via getMe)")
	flag.StringVar(&opts.tokensFile, "tokens-file", "", "Optional text file containing bot tokens and/or @usernames")
	flag.StringVar(&opts.envFiles, "env", ".env,.env.koyeb,.env.koyeb.worker", "Comma-separated .env files to load API_ID/API_HASH/BOT_TOKEN/MULTI_TOKENS from")
	flag.StringVar(&opts.sessionPath, "session", defaultSessionPath(), "Path to persistent Telegram user session JSON")
	flag.StringVar(&opts.phone, "phone", "", "Optional Telegram phone number (international format, e.g. +91...)")
	flag.DurationVar(&opts.delay, "delay", 1500*time.Millisecond, "Delay between bot promotions to stay clear of Telegram rate limits")
	flag.BoolVar(&opts.listChannels, "list-channels", false, "List your channels/supergroups and their -100 IDs, then exit")
	flag.BoolVar(&opts.statsOnly, "stats", false, "Print file/video/message counts for -channel (supports comma-separated IDs) and exit")
	flag.BoolVar(&opts.dryRun, "dry-run", false, "Resolve channel and bots without editing channel admins")
	flag.Parse()

	if !opts.listChannels && strings.TrimSpace(opts.channelRef) == "" {
		fmt.Fprintln(os.Stderr, "Error: -channel (-100..., @username, or t.me/+...) or -list-channels is required.")
		flag.Usage()
		os.Exit(2)
	}

	envValues := loadEnvValues(splitList(opts.envFiles))
	if opts.apiID <= 0 {
		rawID := firstNonEmpty(os.Getenv("API_ID"), envValues["API_ID"])
		if id, err := strconv.Atoi(strings.TrimSpace(rawID)); err == nil {
			opts.apiID = id
		}
	}
	if strings.TrimSpace(opts.apiHash) == "" {
		opts.apiHash = strings.TrimSpace(firstNonEmpty(os.Getenv("API_HASH"), envValues["API_HASH"]))
	}
	if opts.apiID <= 0 || opts.apiHash == "" {
		fmt.Fprintln(os.Stderr, "Error: API_ID and API_HASH are required (set in .env, environment, or -api-id / -api-hash flags).")
		os.Exit(2)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	var botUsernames []string
	if !opts.listChannels && !opts.statsOnly {
		var err error
		botUsernames, err = collectAndResolveBots(ctx, opts, envValues)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error resolving bots: %v\n", err)
			os.Exit(1)
		}
		if len(botUsernames) == 0 {
			fmt.Fprintln(os.Stderr, "Error: no bot usernames or tokens found. Pass -bots @bot1,@bot2 or -tokens-file bots.txt or set BOT_TOKEN/MULTI_TOKENS in .env files.")
			os.Exit(1)
		}
		fmt.Printf("Resolved %d unique bot(s): %s\n", len(botUsernames), formatMentions(botUsernames))
	}

	if err := os.MkdirAll(filepath.Dir(opts.sessionPath), 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not create session dir: %v\n", err)
	}

	client := telegram.NewClient(opts.apiID, opts.apiHash, telegram.Options{
		SessionStorage: &session.FileStorage{Path: opts.sessionPath},
	})

	stdin := bufio.NewReader(os.Stdin)
	authImpl := &terminalAuth{
		defaultPhone: strings.TrimSpace(opts.phone),
		reader:       stdin,
	}

	err := client.Run(ctx, func(ctx context.Context) error {
		status, sErr := client.Auth().Status(ctx)
		if sErr != nil {
			return fmt.Errorf("check auth status: %w", sErr)
		}
		if !status.Authorized {
			fmt.Printf("Signing into Telegram (session will be saved to %s)\n", opts.sessionPath)
			flow := auth.NewFlow(authImpl, auth.SendCodeOptions{})
			if fErr := client.Auth().IfNecessary(ctx, flow); fErr != nil {
				return fmt.Errorf("telegram login failed: %w", fErr)
			}
		}

		api := client.API()
		me, mErr := client.Self(ctx)
		if mErr == nil && me != nil {
			fmt.Printf("Logged in as: %s (@%s, id=%d)\n", strings.TrimSpace(me.FirstName+" "+me.LastName), me.Username, me.ID)
		}

		if opts.listChannels {
			return printOwnedChannels(ctx, api)
		}
		if opts.statsOnly {
			return printChannelStats(ctx, api, splitList(opts.channelRef))
		}

		ch, title, cErr := resolveTargetChannel(ctx, api, opts.channelRef)
		if cErr != nil {
			return fmt.Errorf("resolve target channel %q: %w", opts.channelRef, cErr)
		}
		fmt.Printf("Target Channel: %q (-100%d)\n", title, ch.ChannelID)

		if opts.dryRun {
			fmt.Println("Dry run complete — no channel permissions were modified.")
			return nil
		}

		return promoteBots(ctx, api, ch, botUsernames, opts.delay)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed: %v\n", err)
		os.Exit(1)
	}
}

type terminalAuth struct {
	defaultPhone string
	reader       *bufio.Reader
}

func (a *terminalAuth) prompt(label string) (string, error) {
	fmt.Print(label)
	line, err := a.reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (a *terminalAuth) Phone(_ context.Context) (string, error) {
	if a.defaultPhone != "" {
		return a.defaultPhone, nil
	}
	return a.prompt("Telegram Phone Number (e.g. +919876543210): ")
}

func (a *terminalAuth) Code(_ context.Context, _ *tg.AuthSentCode) (string, error) {
	return a.prompt("Telegram Login Code (OTP): ")
}

func (a *terminalAuth) Password(_ context.Context) (string, error) {
	return a.prompt("2FA Cloud Password (if enabled): ")
}

func (a *terminalAuth) AcceptTermsOfService(_ context.Context, _ tg.HelpTermsOfService) error {
	return errors.New("account does not exist; Telegram sign-up via CLI is disabled")
}

func (a *terminalAuth) SignUp(_ context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errors.New("account does not exist; Telegram sign-up via CLI is disabled")
}

func collectAndResolveBots(ctx context.Context, opts configOpts, envValues map[string]string) ([]string, error) {
	var rawTokens []string
	var usernames []string
	seenUser := make(map[string]struct{})
	seenTok := make(map[string]struct{})

	addUser := func(u string) {
		u = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(u), "\uFEFF"))
		u = strings.TrimSpace(strings.TrimPrefix(u, "@"))
		u = strings.TrimPrefix(u, "https://t.me/")
		u = strings.TrimPrefix(u, "t.me/")
		u = strings.Trim(u, "/")
		if u == "" {
			return
		}
		k := strings.ToLower(u)
		if _, ok := seenUser[k]; !ok {
			seenUser[k] = struct{}{}
			usernames = append(usernames, u)
		}
	}
	addToken := func(tok string) {
		tok = strings.TrimSpace(tok)
		if !reBotToken.MatchString(tok) {
			return
		}
		if _, ok := seenTok[tok]; !ok {
			seenTok[tok] = struct{}{}
			rawTokens = append(rawTokens, tok)
		}
	}
	ingestItem := func(item string) {
		item = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(item), "\uFEFF"))
		if item == "" || strings.HasPrefix(item, "#") {
			return
		}
		if reBotToken.MatchString(item) {
			addToken(item)
		} else {
			addUser(item)
		}
	}

	for _, b := range splitList(opts.botsArg) {
		addUser(b)
	}
	for _, t := range splitList(opts.tokensArg) {
		addToken(t)
	}
	for _, key := range []string{"BOT_TOKEN", "MULTI_TOKENS"} {
		for _, item := range splitList(os.Getenv(key)) {
			ingestItem(item)
		}
		for _, item := range splitList(envValues[key]) {
			ingestItem(item)
		}
	}
	if strings.TrimSpace(opts.tokensFile) != "" {
		raw, err := os.ReadFile(opts.tokensFile)
		if err != nil {
			return nil, fmt.Errorf("read -tokens-file: %w", err)
		}
		for _, item := range splitList(string(raw)) {
			ingestItem(item)
		}
	}

	if len(rawTokens) > 0 {
		resolved := resolveUsernamesViaBotAPI(ctx, rawTokens)
		for _, u := range resolved {
			addUser(u)
		}
	}
	return usernames, nil
}

func resolveUsernamesViaBotAPI(ctx context.Context, tokens []string) []string {
	client := &http.Client{Timeout: 8 * time.Second}
	out := make([]string, len(tokens))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, tok := range tokens {
		wg.Add(1)
		go func(idx int, token string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.telegram.org/bot"+token+"/getMe", nil)
			if err != nil {
				return
			}
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			var body struct {
				OK     bool `json:"ok"`
				Result struct {
					Username string `json:"username"`
				} `json:"result"`
			}
			if json.NewDecoder(resp.Body).Decode(&body) == nil && body.OK && body.Result.Username != "" {
				out[idx] = body.Result.Username
			}
		}(i, tok)
	}
	wg.Wait()

	var clean []string
	for _, u := range out {
		if u != "" {
			clean = append(clean, u)
		}
	}
	return clean
}

func printOwnedChannels(ctx context.Context, api *tg.Client) error {
	chans, err := fetchDialogChannels(ctx, api)
	if err != nil {
		return err
	}
	if len(chans) == 0 {
		fmt.Println("No channels found in your recent dialogs.")
		return nil
	}
	fmt.Printf("Found %d channel(s):\n", len(chans))
	for _, ch := range chans {
		u := ""
		if ch.Username != "" {
			u = " @" + ch.Username
		}
		role := "member"
		if ch.Creator {
			role = "owner"
		} else if ch.AdminRights.PostMessages || ch.AdminRights.AddAdmins {
			role = "admin"
		}
		fmt.Printf("  -100%-14d  %-7s  %s%s\n", ch.ID, "["+role+"]", ch.Title, u)
	}
	return nil
}

func printChannelStats(ctx context.Context, api *tg.Client, refs []string) error {
	chans, err := fetchDialogChannels(ctx, api)
	if err != nil {
		return err
	}
	byID := make(map[int64]*tg.Channel, len(chans))
	for _, ch := range chans {
		byID[ch.ID] = ch
	}

	filters := []tg.MessagesFilterClass{
		&tg.InputMessagesFilterDocument{},
		&tg.InputMessagesFilterVideo{},
		&tg.InputMessagesFilterPhotos{},
	}

	for _, ref := range refs {
		kind, val, pErr := parseChannelReference(ref)
		var ch *tg.InputChannel
		var title string
		if pErr == nil && kind == "id" {
			id, _ := strconv.ParseInt(val, 10, 64)
			if found := byID[id]; found != nil {
				ch = &tg.InputChannel{ChannelID: found.ID, AccessHash: found.AccessHash}
				title = found.Title
			}
		}
		if ch == nil {
			var rErr error
			ch, title, rErr = resolveTargetChannel(ctx, api, ref)
			if rErr != nil {
				fmt.Printf("  %s -> ERROR: %v\n", ref, rErr)
				continue
			}
		}
		peer := &tg.InputPeerChannel{ChannelID: ch.ChannelID, AccessHash: ch.AccessHash}
		hist, hErr := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: peer, Limit: 1})
		totalMsgs := 0
		topID := 0
		if hErr == nil {
			switch hv := hist.(type) {
			case *tg.MessagesChannelMessages:
				totalMsgs = hv.Count
				if len(hv.Messages) > 0 {
					topID = hv.Messages[0].GetID()
				}
			case *tg.MessagesMessagesSlice:
				totalMsgs = hv.Count
				if len(hv.Messages) > 0 {
					topID = hv.Messages[0].GetID()
				}
			case *tg.MessagesMessages:
				totalMsgs = len(hv.Messages)
				if len(hv.Messages) > 0 {
					topID = hv.Messages[0].GetID()
				}
			}
		}
		var docCnt, vidCnt, photoCnt int
		if cnts, cErr := api.MessagesGetSearchCounters(ctx, &tg.MessagesGetSearchCountersRequest{
			Peer:    peer,
			Filters: filters,
		}); cErr == nil {
			for _, sc := range cnts {
				switch sc.Filter.(type) {
				case *tg.InputMessagesFilterDocument:
					docCnt = sc.Count
				case *tg.InputMessagesFilterVideo:
					vidCnt = sc.Count
				case *tg.InputMessagesFilterPhotos:
					photoCnt = sc.Count
				}
			}
		}
		fmt.Printf("-100%-14d  %-26q  posts=%d  top_id=%d  files=%d  videos=%d  photos=%d\n",
			ch.ChannelID, title, totalMsgs, topID, docCnt, vidCnt, photoCnt)
	}
	return nil
}

func resolveTargetChannel(ctx context.Context, api *tg.Client, raw string) (*tg.InputChannel, string, error) {
	refKind, val, err := parseChannelReference(raw)
	if err != nil {
		return nil, "", err
	}
	switch refKind {
	case "id":
		targetID, _ := strconv.ParseInt(val, 10, 64)
		chans, err := fetchDialogChannels(ctx, api)
		if err != nil {
			return nil, "", err
		}
		for _, ch := range chans {
			if ch.ID == targetID {
				return &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, ch.Title, nil
			}
		}
		return nil, "", fmt.Errorf("channel -100%d not found in your dialogs (check -list-channels)", targetID)

	case "invite":
		res, err := api.MessagesCheckChatInvite(ctx, val)
		if err != nil {
			return nil, "", err
		}
		if already, ok := res.(*tg.ChatInviteAlready); ok {
			if ch, ok := already.Chat.(*tg.Channel); ok {
				return &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, ch.Title, nil
			}
		}
		return nil, "", errors.New("you are not a member/admin of that invite link channel yet, or it is a basic group instead of a channel/supergroup")

	case "username":
		resolved, err := api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: val})
		if err != nil {
			return nil, "", err
		}
		for _, c := range resolved.Chats {
			if ch, ok := c.(*tg.Channel); ok {
				return &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}, ch.Title, nil
			}
		}
		return nil, "", fmt.Errorf("@%s did not resolve to a Telegram channel", val)
	}
	return nil, "", fmt.Errorf("unsupported channel reference %q", raw)
}

func fetchDialogChannels(ctx context.Context, api *tg.Client) ([]*tg.Channel, error) {
	var all []*tg.Channel
	seen := make(map[int64]struct{})

	offsetDate := 0
	offsetID := 0
	var offsetPeer tg.InputPeerClass = &tg.InputPeerEmpty{}

	for page := 0; page < 15; page++ {
		res, err := api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{
			OffsetDate: offsetDate,
			OffsetID:   offsetID,
			OffsetPeer: offsetPeer,
			Limit:      100,
		})
		if err != nil {
			return nil, err
		}

		var dialogs []tg.DialogClass
		var chats []tg.ChatClass
		var users []tg.UserClass
		var msgs []tg.MessageClass
		hasMore := false

		switch v := res.(type) {
		case *tg.MessagesDialogs:
			dialogs, chats, users, msgs = v.Dialogs, v.Chats, v.Users, v.Messages
		case *tg.MessagesDialogsSlice:
			dialogs, chats, users, msgs = v.Dialogs, v.Chats, v.Users, v.Messages
			hasMore = len(dialogs) >= 100
		}

		chatMap := make(map[int64]*tg.Channel, len(chats))
		basicMap := make(map[int64]bool)
		userMap := make(map[int64]int64)
		for _, c := range chats {
			if ch, ok := c.(*tg.Channel); ok && ch != nil {
				chatMap[ch.ID] = ch
				if _, exists := seen[ch.ID]; !exists {
					seen[ch.ID] = struct{}{}
					all = append(all, ch)
				}
			} else if chat, ok := c.(*tg.Chat); ok && chat != nil {
				basicMap[chat.ID] = true
			}
		}
		for _, u := range users {
			if usr, ok := u.(*tg.User); ok && usr != nil {
				userMap[usr.ID] = usr.AccessHash
			}
		}
		if !hasMore || len(dialogs) == 0 {
			break
		}

		msgDates := make(map[int]int, len(msgs))
		for _, m := range msgs {
			switch mm := m.(type) {
			case *tg.Message:
				msgDates[mm.ID] = mm.Date
			case *tg.MessageService:
				msgDates[mm.ID] = mm.Date
			}
		}

		lastDlg, ok := dialogs[len(dialogs)-1].(*tg.Dialog)
		if !ok {
			break
		}
		offsetID = lastDlg.TopMessage
		offsetDate = msgDates[lastDlg.TopMessage]
		switch p := lastDlg.Peer.(type) {
		case *tg.PeerChannel:
			if ch := chatMap[p.ChannelID]; ch != nil {
				offsetPeer = &tg.InputPeerChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
			} else {
				offsetPeer = &tg.InputPeerEmpty{}
			}
		case *tg.PeerChat:
			offsetPeer = &tg.InputPeerChat{ChatID: p.ChatID}
		case *tg.PeerUser:
			offsetPeer = &tg.InputPeerUser{UserID: p.UserID, AccessHash: userMap[p.UserID]}
		default:
			offsetPeer = &tg.InputPeerEmpty{}
		}
	}
	return all, nil
}

func fetchExistingAdminUsernames(ctx context.Context, api *tg.Client, ch *tg.InputChannel) map[string]bool {
	out := make(map[string]bool)
	res, err := api.ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{
		Channel: ch,
		Filter:  &tg.ChannelParticipantsAdmins{},
		Limit:   200,
	})
	if err != nil {
		return out
	}
	if cp, ok := res.(*tg.ChannelsChannelParticipants); ok {
		for _, u := range cp.Users {
			if usr, ok := u.(*tg.User); ok && usr != nil && usr.Username != "" {
				out[strings.ToLower(usr.Username)] = true
			}
		}
	}
	return out
}

func promoteBots(ctx context.Context, api *tg.Client, ch *tg.InputChannel, botUsernames []string, delay time.Duration) error {
	existingAdmins := fetchExistingAdminUsernames(ctx, api, ch)
	rights := tg.ChatAdminRights{
		PostMessages:   true,
		EditMessages:   true,
		DeleteMessages: true,
		InviteUsers:    true,
		PinMessages:    true,
		Other:          true,
	}
	rights.SetFlags()

	promoted := 0
	var missing []string
	for i, uname := range botUsernames {
		if existingAdmins[strings.ToLower(uname)] {
			promoted++
			fmt.Printf("[%d/%d] @%s -> Already Admin OK\n", i+1, len(botUsernames), uname)
			continue
		}
		user, err := resolveBotUserWithBackoff(ctx, api, uname)
		if err != nil {
			missing = append(missing, "@"+uname)
			fmt.Printf("[%d/%d] @%s -> FAILED resolving username: %v\n", i+1, len(botUsernames), uname, err)
			continue
		}
		if !user.Bot {
			fmt.Printf("[%d/%d] @%s -> SKIPPED (not a bot account)\n", i+1, len(botUsernames), uname)
			continue
		}

		if err := editAdminWithBackoff(ctx, api, ch, user, rights); err != nil {
			fmt.Printf("[%d/%d] @%s -> FAILED editAdmin: %v\n", i+1, len(botUsernames), uname, err)
			if strings.Contains(err.Error(), "FRESH_CHANGE_ADMINS_FORBIDDEN") {
				for j := i; j < len(botUsernames); j++ {
					if !existingAdmins[strings.ToLower(botUsernames[j])] {
						missing = append(missing, "@"+botUsernames[j])
					}
				}
				fmt.Printf("\nTelegram blocked editAdmin on this brand-new MTProto session (24-hour anti-hijack rule: FRESH_CHANGE_ADMINS_FORBIDDEN).\n")
				fmt.Printf("Your login session is saved! Re-run this exact command in 24h (no OTP needed), OR add these remaining bot(s) manually from your phone Telegram app:\n  %s\n", strings.Join(missing, ", "))
				return err
			}
			missing = append(missing, "@"+uname)
		} else {
			promoted++
			fmt.Printf("[%d/%d] @%s (id=%d) -> Promoted as Admin OK\n", i+1, len(botUsernames), uname, user.ID)
		}

		if i+1 < len(botUsernames) && delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
	}

	fmt.Printf("\nDone! %d / %d bot(s) are Admins on -100%d.\n", promoted, len(botUsernames), ch.ChannelID)
	fmt.Printf("Now open AuroraPlay Admin Panel -> Settings -> Archive Channels and paste: -100%d\n", ch.ChannelID)
	return nil
}

func resolveBotUserWithBackoff(ctx context.Context, api *tg.Client, uname string) (*tg.User, error) {
	for attempt := 0; attempt < 4; attempt++ {
		res, err := api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: uname})
		if err == nil {
			for _, u := range res.Users {
				if usr, ok := u.(*tg.User); ok && usr != nil {
					return usr, nil
				}
			}
			return nil, errors.New("user not found")
		}
		if d, ok := tgerr.AsFloodWait(err); ok {
			wait := d + 1500*time.Millisecond
			fmt.Printf("  FLOOD_WAIT %s on resolve @%s, waiting...\n", wait, uname)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
				continue
			}
		}
		return nil, err
	}
	return nil, errors.New("exhausted retries")
}

func editAdminWithBackoff(ctx context.Context, api *tg.Client, ch *tg.InputChannel, user *tg.User, rights tg.ChatAdminRights) error {
	req := &tg.ChannelsEditAdminRequest{
		Channel:     ch,
		UserID:      &tg.InputUser{UserID: user.ID, AccessHash: user.AccessHash},
		AdminRights: rights,
	}
	req.SetRank("AuroraPlay")
	req.SetFlags()

	for attempt := 0; attempt < 4; attempt++ {
		_, err := api.ChannelsEditAdmin(ctx, req)
		if err == nil {
			return nil
		}
		if d, ok := tgerr.AsFloodWait(err); ok {
			wait := d + 2*time.Second
			fmt.Printf("  FLOOD_WAIT %s promoting @%s, waiting...\n", wait, user.Username)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
				continue
			}
		}
		return err
	}
	return errors.New("exhausted retries")
}

func parseChannelReference(raw string) (kind string, val string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", errors.New("empty channel reference")
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "https://t.me/+") {
		return "invite", strings.TrimSpace(s[len("https://t.me/+"):]), nil
	}
	if strings.HasPrefix(lower, "http://t.me/+") {
		return "invite", strings.TrimSpace(s[len("http://t.me/+"):]), nil
	}
	if strings.HasPrefix(lower, "t.me/+") {
		return "invite", strings.TrimSpace(s[len("t.me/+"):]), nil
	}
	if strings.HasPrefix(s, "+") && len(s) > 3 {
		return "invite", strings.TrimSpace(s[1:]), nil
	}
	if strings.HasPrefix(lower, "https://t.me/") {
		s = "@" + strings.Trim(s[len("https://t.me/"):], "/")
	} else if strings.HasPrefix(lower, "t.me/") {
		s = "@" + strings.Trim(s[len("t.me/"):], "/")
	}
	if strings.HasPrefix(s, "@") {
		u := strings.TrimSpace(strings.TrimPrefix(s, "@"))
		if u == "" {
			return "", "", errors.New("invalid channel @username")
		}
		return "username", u, nil
	}
	cleanNum := strings.TrimPrefix(s, "-100")
	id, pErr := strconv.ParseInt(cleanNum, 10, 64)
	if pErr != nil || id <= 0 {
		return "", "", fmt.Errorf("invalid channel ID or @username: %q", raw)
	}
	return "id", strconv.FormatInt(id, 10), nil
}

func loadEnvValues(paths []string) map[string]string {
	merged := make(map[string]string)
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			idx := strings.IndexByte(line, '=')
			if idx <= 0 {
				continue
			}
			k := strings.TrimSpace(line[:idx])
			v := strings.TrimSpace(line[idx+1:])
			v = strings.Trim(v, `"'`)
			if (k == "MULTI_TOKENS" || k == "BOT_TOKEN") && merged[k] != "" && v != "" {
				merged[k] += "," + v
			} else if merged[k] == "" && v != "" {
				merged[k] = v
			}
		}
	}
	return merged
}

func splitList(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';' || r == ' ' || r == '\t'
	})
	var out []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func formatMentions(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "@" + n
	}
	return strings.Join(out, ", ")
}
