// ishita-music-bot is the Go rewrite of main-music-rx: /start, /play, /skip,
// /stop, /pause, /resume, /queue, /playlist (MongoDB-backed, same
// database/collections as the Python bot), admin moderation (/ban /unban
// /kick /mute /unmute /tmute), /prime (premium users, overriding to a
// dedicated play-api server) and /broadcast (/bstatus /bcancel), all served
// over a Telegram Bot API webhook (not long-polling/TDLib) so the bot is a
// plain, fast HTTP service instead of a persistent poller.
//
// Scope note (deliberate, not an oversight): i18n (the original bot's
// multi-language UI text) is not ported — everything here is English only.
// Couples and welcome-image features are dropped entirely, per the
// project's explicit decision to remove them in this rewrite. /vplay
// (video playback) has server routing wired up (playrouter.VideoServerFor)
// but no command handler yet.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ishitakaul07-exe/Ishita-music/internal/core/ytdlp"
	engine "github.com/ishitakaul07-exe/Ishita-music/internal/playapi/app"
	"github.com/ishitakaul07-exe/Ishita-music/internal/playapi/config"
	"github.com/ishitakaul07-exe/Ishita-music/internal/playrouter"
	"github.com/ishitakaul07-exe/Ishita-music/internal/queue"
	"github.com/ishitakaul07-exe/Ishita-music/internal/store"
	"github.com/ishitakaul07-exe/Ishita-music/internal/telegram"
	"github.com/ishitakaul07-exe/Ishita-music/internal/ytapi"
)

const adminUpdatesChatID int64 = -1005741464668

type App struct {
	tg          *telegram.Client
	router      *playrouter.Router
	yt          *ytapi.Client
	queue       *queue.Manager
	db          *store.Store
	log         *slog.Logger
	ownerID     int64
	ownerIDs    map[int64]bool
	startedAt   time.Time
	botID       int64
	botUsername string

	// Clone-bot support (see clone.go). isClone marks an App that speaks
	// through a user-supplied token rather than the main one.
	isClone    bool
	clones     *cloneRegistry
	mainToken  string
	webhookURL string

	broadcast  *broadcastState
	premium    *premiumCache
	playLocks  *chatLocks
	progress   *progressTracker
	precache   *precacher
	assistants *assistantGuard
	promo      *promoter
	limiter    *commandLimiter

	adminMu    sync.Mutex
	adminCache map[string]adminVerdict

	// groupMembers contains only members observed through group messages
	// and Telegram's new_chat_members updates during this process lifetime.
	memberMu sync.RWMutex
	groupMembers map[int64]map[int64]telegram.User

	amcmdMu       sync.Mutex
	amcmdUnlocked map[int64]time.Time

	// pendingPlay holds the track a chat was trying to play when every
	// assistant account turned out to be rate-limited, so the "I've added
	// it" button can carry on from there instead of asking the user to
	// type the search again.
	//
	// It is deliberately not the queue: a play that never started is
	// dropped from the queue so it can't wedge the chat, and parking a
	// copy here keeps that property while still making the button useful.
	pendingMu   sync.Mutex
	pendingPlay map[int64]queue.Song

	autoplayMu sync.RWMutex
	autoplay   map[int64]bool
	autoplayJapanese map[int64]bool
	autoplayRecent map[int64][]string
	hitMusicEnabled map[int64]bool
	hitMusicNextEnglish map[int64]bool
	hitMusicRecent map[int64][]string

	maintenance     atomic.Bool
	offline         atomic.Bool
	maintenanceMu   sync.Mutex
	maintenanceLast map[int64]time.Time
	welcomeMu sync.Mutex
	welcomeDrafts map[int64]*welcomeDraft
}

// rememberPendingPlay parks song as chatID's resume target.
func (a *App) rememberPendingPlay(chatID int64, song queue.Song) {
	a.pendingMu.Lock()
	defer a.pendingMu.Unlock()
	if a.pendingPlay == nil {
		a.pendingPlay = make(map[int64]queue.Song)
	}
	a.pendingPlay[chatID] = song
}

// takePendingPlay removes and returns chatID's resume target, if it has
// one. Taking rather than reading means a second tap of the button can't
// start the same song twice.
func (a *App) takePendingPlay(chatID int64) (queue.Song, bool) {
	a.pendingMu.Lock()
	defer a.pendingMu.Unlock()
	song, ok := a.pendingPlay[chatID]
	if ok {
		delete(a.pendingPlay, chatID)
	}
	return song, ok
}

func main() {
	log := slog.Default()

	token := firstEnv("BOT_TOKEN", "TOKEN")
	if token == "" {
		log.Error("BOT_TOKEN is not set. Create a bot with @BotFather and put its token there")
		os.Exit(1)
	}
	cfg := config.Load()
	if cfg.APIID == 0 || cfg.APIHash == "" {
		log.Error("API_ID and API_HASH are not set. Get them at https://my.telegram.org")
		os.Exit(1)
	}
	port := getenv("PORT", "8000")
	webhookURL := os.Getenv("WEBHOOK_URL")
	ownerIDs, ownerID := loadMainOwnerIDs()
	mongoURI := os.Getenv("MONGO_URI")

	// The music source and the playback engine both run inside this process.
	// The engine only listens on 127.0.0.1 and the bot is its one client.
	dl := ytdlp.New(ytdlp.Config{
		Bin:         cfg.YTDLPPath,
		CookiesFile: cookiesFile(cfg.CookiesFile),
		ExtraArgs:   cfg.YTDLPArgs,
	})
	cfg.BotWebhookURL = "http://127.0.0.1:" + port + "/playapi-events"
	engine.Start(cfg, dl)
	servers := []string{"http://127.0.0.1:" + cfg.Port}

	var db *store.Store
	if mongoURI == "" {
		log.Info("MONGO_URI is not set, so playlists, premium users, broadcast and clone bots are off")
	} else {
		var err error
		db, err = store.Connect(mongoURI)
		if err != nil {
			log.Error("mongo connect failed, so playlists, premium users, broadcast and clone bots are off", "err", err)
			db = nil
		}
	}

	app := &App{
		tg:        telegram.New(token),
		router:    playrouter.New(servers),
		yt:        ytapi.New(dl),
		queue:     queue.New(),
		db:        db,
		log:       log,
		ownerID:   ownerID,
		ownerIDs:  ownerIDs,
		startedAt: time.Now(),
		broadcast: newBroadcastState(),
		premium:   newPremiumCache(),
		playLocks: newChatLocks(),
		progress:  newProgressTracker(),
		autoplay:  make(map[int64]bool),
		autoplayJapanese: make(map[int64]bool),
		hitMusicEnabled: make(map[int64]bool),
		hitMusicNextEnglish: make(map[int64]bool),
		hitMusicRecent: make(map[int64][]string),
		precache:  newPrecacher("http://127.0.0.1:"+cfg.Port+"/cache?url=", log),

		clones:     newCloneRegistry(),
		mainToken:  token,
		webhookURL: webhookURL,
	}
	// Warm the Japan chart cache during startup so the first autoplay
	// transition doesn't have to wait for a playlist fetch.
	go func() {
		if _, err := app.yt.JapanChartSongs(); err != nil {
			log.Warn("Japan chart preload failed; autoplay will retry when needed", "err", err)
		}
	}()

	me, err := app.tg.GetMe()
	if err != nil {
		log.Error("Telegram rejected BOT_TOKEN", "err", err)
		os.Exit(1)
	}
	app.router.SetBotID(strconv.FormatInt(me.ID, 10))
	app.botID = me.ID
	app.botUsername = me.Username
	// Build the Add Me button from Telegram's verified username; an empty URL
	// makes Telegram reject the entire /start inline keyboard.
	if me.Username != "" {
		addToGroupURL = "https://t.me/" + me.Username + "?startgroup=true"
	}
	log.Info("bot identified", "username", me.Username)
	app.assistants = newAssistantGuard(app.tg, app.router, log)
	app.promo = newPromoter(app.tg)
	app.limiter = newCommandLimiter()
	app.adminCache = make(map[string]adminVerdict)
	app.maintenanceLast = make(map[int64]time.Time)
	go func() {
		for range time.Tick(30 * time.Minute) {
			app.limiter.Sweep()
		}
	}()
	go app.publishCommands() // refresh the "/" menu without delaying startup

	if db != nil {
		app.premium.refresh(db)
		go func() {
			for range time.Tick(2 * time.Minute) {
				app.premium.refresh(db)
			}
		}()
	}

	go app.router.PollLoadsForever(15*time.Second, log)

	if webhookURL != "" {
		if err := app.tg.SetWebhook(webhookURL); err != nil {
			log.Warn("failed to register webhook", "err", err)
		} else {
			log.Info("webhook registered", "url", webhookURL)
		}
	} else {
		// No public address to receive updates on, so ask Telegram for them.
		_ = app.tg.DeleteWebhook()
		go app.pollUpdates()
		log.Info("WEBHOOK_URL is not set, receiving updates by polling")
	}

	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	http.HandleFunc("/webhook", app.handleWebhook)
	http.HandleFunc("/clone/", app.handleCloneWebhook)
	http.HandleFunc("/playapi-events", app.handlePlayAPIEvent)

	// Heroku restarts dynos daily and on every deploy, announcing it with
	// SIGTERM before killing the process. Catch it, write the queues to
	// Mongo, and exit — otherwise every group's lined-up songs disappear
	// at that moment with nothing said in the chat.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-stop
		log.Info("shutdown signal received, saving queues", "signal", sig.String())
		app.saveQueues()
		os.Exit(0)
	}()

	// Pick up whatever the previous run was playing. In the background so
	// the webhook server starts accepting updates immediately — Telegram
	// retries on a closed port and a slow boot would pile up a backlog.
	go app.restoreQueues()
	go app.deliverRestartNotice()

	log.Info("ishita-music-bot starting", "port", port)
	if err := http.ListenAndServe(":"+port, nil); err != nil {
		log.Error("server exited", "err", err)
		os.Exit(1)
	}
}

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// cookiesFile returns the cookies file to hand to yt-dlp: COOKIES_FILE when
// set, otherwise a private temporary file written from the COOKIES text, so
// the cookies never have to live in the image or the repository.
func cookiesFile(path string) string {
	if path != "" {
		return path
	}
	text := os.Getenv("COOKIES")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	f, err := os.CreateTemp("", "cookies-*.txt")
	if err != nil {
		slog.Warn("couldn't create cookies temp file", "err", err)
		return ""
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		slog.Warn("couldn't write cookies temp file", "err", err)
		return ""
	}
	return f.Name()
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func (a *App) handleWebhook(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	var u telegram.Update
	if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
		w.WriteHeader(http.StatusOK) // never make Telegram retry-storm on a bad body
		return
	}
	w.WriteHeader(http.StatusOK)

	// Handle in the background so Telegram's webhook POST returns
	// immediately — playback can take a while (see play-api's own ping
	// mechanism for why), and Telegram expects a fast 200.
	go a.processUpdate(u)
}

// processUpdate runs one update through this bot — the main one or a clone.
func (a *App) processUpdate(u telegram.Update) {
	defer func() {
		if rec := recover(); rec != nil {
			a.log.Error("panic handling update", "recover", rec)
		}
	}()

	switch {
	case u.Message != nil:
		a.clones.remember(u.Message.Chat.ID, a)

		// Save every human sender seen by the main bot or any clone. This
		// keeps /users accurate for private chats and group activity alike.
		// Run persistence in the background so commands remain responsive.
		msg := u.Message
		if msg.From != nil && !msg.From.IsBot {
			if msg.Chat.Type == "group" || msg.Chat.Type == "supergroup" {
				a.rememberGroupMember(msg.Chat.ID, *msg.From)
			}
			go func() {
				if a.db != nil {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					err := a.db.SaveKnownUser(
						ctx, msg.From.ID, msg.Chat.ID,
						msg.From.FirstName, msg.From.LastName, msg.From.Username,
					)
					cancel()
					if err != nil {
						a.log.Debug("SaveKnownUser failed", "user_id", msg.From.ID, "err", err)
					}
				}
				if !a.isClone {
					a.notifyOwner(msg)
					a.registerBroadcastChat(msg.Chat)
				}
			}()
		}

		if len(u.Message.NewChatMembers) > 0 {
			if u.Message.Chat.Type == "group" || u.Message.Chat.Type == "supergroup" {
				for _, member := range u.Message.NewChatMembers {
					if !member.IsBot { a.rememberGroupMember(u.Message.Chat.ID, member) }
				}
			}
			if !a.isClone { a.handleWelcomeNewMembers(u.Message) }
		}
		a.handleMessage(u.Message)

	case u.ChatJoinRequest != nil:
		if !a.isClone {
			a.handleJoinRequest(u.ChatJoinRequest)
		}

	case u.MyChatMember != nil:
		if !a.isClone {
			a.handleBotGroupMembershipChange(u.MyChatMember)
		}

	case u.CallbackQuery != nil:
		if u.CallbackQuery.Message != nil {
			a.clones.remember(u.CallbackQuery.Message.Chat.ID, a)
		}
		a.handleCallback(u.CallbackQuery)
	}
}

// registerBroadcastChat records chatID so /broadcast can reach it later —
// matches main-music-rx's registration in start_handler, but done on every
// incoming message instead of just /start so a chat isn't missed if a user
// never explicitly ran /start.
func (a *App) registerBroadcastChat(chat telegram.Chat) {
	if a.db == nil {
		return
	}
	kind := "group"
	if chat.Type == "private" {
		kind = "private"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.db.RegisterBroadcastChat(ctx, chat.ID, kind); err != nil {
		a.log.Debug("registerBroadcastChat failed", "chat_id", chat.ID, "err", err)
	}
}

func (a *App) handleMessage(m *telegram.Message) {
	// Any new command ends an unfinished welcome setup for this user.
	// Do not let media/text capture consume commands such as /play or /help.
	if m != nil && m.From != nil && strings.HasPrefix(strings.TrimSpace(m.Text), "/") {
		a.welcomeMu.Lock()
		if d := a.welcomeDrafts[m.Chat.ID]; d != nil && d.UserID == m.From.ID {
			delete(a.welcomeDrafts, m.Chat.ID)
		}
		a.welcomeMu.Unlock()
	}
	if a.handleWelcomeInput(m) { return }
	if a.moderateAdultContent(m) {
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		text = strings.TrimSpace(m.Caption)
	}
	if text == "" {
		return
	}

	fields := strings.Fields(text)
	cmd := strings.ToLower(fields[0])
	if at := strings.IndexByte(cmd, '@'); at != -1 {
		cmd = cmd[:at]
	}
	args := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))

	// Owners and anyone holding the "maintenance" permission keep working
	// while the bot is in maintenance or switched off. Do not query MongoDB
	// for every ordinary command: the permission is relevant only while the
	// bot is actually in maintenance/offline mode.
	isOwner := m.From != nil && a.isMainOwner(m.From.ID)
	canBypass := isOwner
	if !canBypass && (a.maintenance.Load() || a.offline.Load()) && m.From != nil {
		canBypass = a.hasOwnerPermission(m.From.ID, "maintenance")
	}

	if !canBypass && isPublicCommand(cmd) && !(cmd == "/start" && strings.HasPrefix(args, "jr_")) {
		if a.maintenance.Load() {
			a.sendMaintenanceReply(m)
			return
		}
		if a.offline.Load() {
			a.sendOwnerOfflineReply(m)
			return
		}
	}

	// Throttle before doing any work. Ported from the Python bot's
	// check_abuse: per user, four commands per six seconds. Anything past
	// that is someone leaning on a button, and every one of these commands
	// costs real Telegram calls and play-api work.
	if strings.HasPrefix(cmd, "/") && m.From != nil {
		if allowed, warn := a.limiter.Allow(m.From.ID); !allowed {
			if warn {
				_, _ = a.tg.SendMessage(m.Chat.ID, "⏳ Easy — give me a second to catch up.", nil)
			}
			return
		}
	}


	// Keep owner-only commands available on the main bot only.
	if a.isClone {
		switch cmd {
		case "/broadcast", "/abroadcast", "/pinbroadcast", "/pinall", "/unpinall", "/pinstatus", "/pinbcancel", "/bstatus", "/bcancel",
			"/dbroadcast", "/say", "/dsay",
			"/prime", "/unprime", "/checkprime",
			"/live", "/clones", "/maintenance", "/resetclones", "/restart",
			"/off", "/on", "/bottoken",
			"/owner", "/addowner", "/editowner", "/removeowner", "/owners", "/adminnotify":
			return
		}
	}

	switch cmd {
	case "/maintenance":
		a.cmdMaintenance(m, args)
	case "/off":
		a.cmdOffline(m, true)
	case "/on":
		a.cmdOffline(m, false)
	case "/clone":
		a.cmdClone(m, args)
	case "/unclone":
		a.cmdUnclone(m, args)
	case "/clones":
		a.cmdClones(m)
	case "/bottoken":
		a.cmdBotToken(m)
	case "/resetclones":
		a.cmdResetClones(m)
	case "/restart":
		a.cmdReset(m)
	case "/start":
		a.cmdStart(m, args)
	case "/banner":
		a.cmdJoinBanner(m)
	case "/bannerlist":
		a.cmdJoinBannerList(m)
	case "/removebanner":
		a.cmdRemoveJoinBanners(m)
	case "/setwelcome":
		a.cmdSetWelcome(m)
	case "/removewelcome":
		a.cmdRemoveWelcome(m)
	case "/nsfw":
		if !a.isClone {
			a.cmdNSFW(m, args)
		}
	case "/report":
		if !a.isClone {
			a.cmdReport(m)
		}
	case "/play":
		a.cmdPlay(m, args)
	case "/autoplay":
		a.cmdAutoplay(m)
	case "/jautoplay":
		a.cmdJAutoplay(m)
	case "/famplay":
		a.cmdHitMusic(m, args)
	case "/skip", "/next":
		if a.requireControlAdminCmd(m) {
			a.cmdSkip(m.Chat.ID, actorOf(m.From))
		}
	case "/stop", "/end":
		a.cmdStopGuarded(m)
	case "/pause":
		if a.requireControlAdminCmd(m) {
			a.cmdPause(m.Chat.ID, actorOf(m.From))
		}
	case "/resume", "/unpause":
		if a.requireControlAdminCmd(m) {
			a.cmdResume(m.Chat.ID, actorOf(m.From))
		}
	case "/tagall":
		a.cmdTagAll(m)
	case "/queue":
		a.cmdQueue(m.Chat.ID)
	case "/clear":
		if a.requireControlAdminCmd(m) {
			a.cmdClear(m.Chat.ID, actorOf(m.From))
		}
	case "/ping":
		a.cmdPing(m.Chat.ID)
	case "/font":
		a.cmdFont(m, args)
	case "/fonts":
		a.cmdFonts(m)
	case "/help":
		a.cmdHelp(m.Chat.ID)
	case "/playlist":
		a.cmdPlaylist(m)
	case "/transferplaylist":
		a.cmdTransferPlaylist(m)
	case "/ban":
		a.cmdBan(m, args)
	case "/unban":
		a.cmdUnban(m, args)
	case "/kick":
		a.cmdKick(m, args)
	case "/mute":
		a.cmdMute(m, args)
	case "/unmute":
		a.cmdUnmute(m, args)
	case "/tmute":
		a.cmdTmute(m, args)
	case "/prime":
		if a.requireOwnerPermission(m, "premium") {
			a.cmdPrime(m, args)
		}
	case "/unprime":
		if a.requireOwnerPermission(m, "premium") {
			a.cmdUnprime(m, args)
		}
	case "/checkprime":
		if a.requireOwnerPermission(m, "premium") {
			a.cmdCheckPrime(m, args)
		}
	case "/primelist":
		if a.requireOwnerPermission(m, "premium") {
			a.cmdPrimeList(m)
		}
	case "/broadcast":
		a.cmdBroadcast(m, args)
	case "/abroadcast":
		a.cmdAdminBroadcast(m, args)
	case "/pinbroadcast":
		a.cmdPinBroadcast(m, args)
	case "/pinall":
		a.cmdPinAll(m)
	case "/unpinall":
		a.cmdUnpinAll(m)
	case "/pinstatus":
		a.cmdPinStatus(m)
	case "/pinbcancel":
		a.cmdPinBroadcastCancel(m)
	case "/bstatus":
		a.cmdBroadcastStatus(m)
	case "/bcancel":
		a.cmdBroadcastCancel(m)
	case "/dbroadcast":
		a.cmdDBroadcast(m)
	case "/say":
		a.cmdSay(m, args)
	case "/dsay":
		a.cmdDSay(m)
	case "/audit":
		a.cmdAudit(m, args)
	case "/groups":
		a.cmdGroups(m, args)
	case "/id":
		a.cmdID(m, args)
	case "/info":
		a.cmdInfo(m, args)
	case "/users":
		if a.requireOwnerPermission(m, "stats") {
			a.cmdUsers(m, args)
		}
	case "/stats":
		a.cmdStats(m)
	case "/assistant":
		a.cmdAssistant(m)
	case "/live":
		a.cmdLive(m)
	case "/admin":
		a.cmdOwner(m)
	case "/addadmin":
		a.cmdAddOwner(m)
	case "/editadmin":
		a.cmdEditOwner(m)
	case "/removeadmin":
		a.cmdRemoveOwner(m)
	case "/admins":
		a.cmdOwners(m)
	case "/adminnotify":
		a.cmdAdminNotify(m, args)
	case "/amcommands":
		a.cmdAMCommands(m, args)
	case "/setamcmd":
		a.cmdSetAMCommandCode(m, args)
	}

}

func (a *App) handleCallback(cq *telegram.CallbackQuery) {
	if strings.HasPrefix(cq.Data, "jr_verify:") {
		a.cbVerifyJoinRequest(cq)
		return
	}
	if a.handleOwnerCallback(cq) {
		return
	}
	if (a.maintenance.Load() || a.offline.Load()) &&
		(cq.From == nil || !a.hasOwnerPermission(cq.From.ID, "maintenance")) {
		_ = a.tg.AnswerCallbackQuery(
			cq.ID,
			"⚠️ Bot is currently offline. Please try again later.",
		)
		return
	}

	if cq.Message == nil {
		return
	}
	if strings.HasPrefix(cq.Data, "welcome:") { a.handleWelcomeCallback(cq); return }
	chatID := cq.Message.Chat.ID

	switch {
	case cq.Data == "skip", cq.Data == "stop", cq.Data == "pause", cq.Data == "resume":
		// Same rule as the typed commands — the player card's buttons are
		// visible to everyone in the group, so without this they were the
		// easy way around the check.
		if !a.requireControlAdminCallback(cq) {
			return
		}
		switch cq.Data {
		case "skip":
			a.cmdSkip(chatID, actorOf(cq.From))
		case "stop":
			a.cmdStop(chatID, actorOf(cq.From))
		case "pause":
			a.cmdPause(chatID, actorOf(cq.From))
		case "resume":
			a.cmdResume(chatID, actorOf(cq.From))
		}
	case cq.Data == "add_to_playlist":
		a.cbAddToPlaylist(cq)
	case cq.Data == "lyrics":
		song, ok := a.queue.Current(chatID)
		if !ok {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "No song is playing right now.")
			return
		}
		lyricsURL := "https://genius.com/search?q=" + url.QueryEscape(song.Title)
		_ = a.tg.AnswerCallbackQuery(cq.ID, "Opening lyrics search…")
		_, _ = a.tg.SendMessage(chatID, "🎤 Lyrics search for <b>"+htmlEscape(song.Title)+"</b>:\n"+lyricsURL, nil)
	case cq.Data == "autoplay_toggle":
		// Autoplay is a shared chat preference, so any group member may toggle it.
		enabled := a.toggleAutoplay(chatID)
		song, ok := a.queue.Current(chatID)
		if ok {
			_ = a.tg.EditMessageReplyMarkup(chatID, cq.Message.MessageID,
				playerKeyboardFor(song.Title, 0, iso8601ToSeconds(song.Duration), enabled))
		}
		label := "Autoplay turned OFF."
		if enabled {
			label = "Autoplay turned ON. I'll find a related track when the queue ends."
		}
		_ = a.tg.AnswerCallbackQuery(cq.ID, label)
	case cq.Data == "play_playlist":
		a.cbPlayPlaylist(cq)
	case strings.HasPrefix(cq.Data, "playlist_page|"):
		a.cbPlaylistPage(cq)
	case strings.HasPrefix(cq.Data, "users_page|"):
		if !a.requireCallbackPermission(cq, "stats") {
			return
		}
		a.cbUsersPage(cq)
	case strings.HasPrefix(cq.Data, "premium_page|"):
		if !a.requireCallbackPermission(cq, "premium") {
			return
		}
		a.cbPremiumPage(cq)
	case strings.HasPrefix(cq.Data, "playlist_detail|"):
		a.cbPlaylistDetail(cq)
	case strings.HasPrefix(cq.Data, "play_song|"):
		a.cbPlaySong(cq)
	case strings.HasPrefix(cq.Data, "remove_from_playlist|"):
		a.cbRemoveFromPlaylist(cq)
	case strings.HasPrefix(cq.Data, "queue_playnow|"):
		// This jumps the queue and skips the current song, so it's the
		// same privilege as pressing skip.
		if !a.requireControlAdminCallback(cq) {
			return
		}
		a.cbQueuePlayNow(cq)
	case strings.HasPrefix(cq.Data, "queue_remove|"):
		// Binning a song someone else queued is the same kind of power as
		// skipping one, so it answers to the same rule.
		if !a.requireControlAdminCallback(cq) {
			return
		}
		a.cbQueueRemove(cq)
	case cq.Data == "clear":
		if !a.requireControlAdminCallback(cq) {
			return
		}
		a.cmdClear(chatID, actorOf(cq.From))
	case cq.Data == "progress":
		// The progress bar is a button purely so it can render inside the
		// keyboard; tapping it just reports where the track is, as an
		// alert, rather than doing anything.
		_ = a.tg.AnswerCallbackQuery(cq.ID, a.progressText(chatID))
	case cq.Data == "assistant_added":
		a.cbAssistantAdded(cq)
	case cq.Data == "show_help":
		a.cbShowHelp(cq)
	case cq.Data == "help_music":
		a.cbHelpPage(cq, helpMusicText)
	case cq.Data == "help_admin":
		if cq.From == nil || !a.isMainOwner(cq.From.ID) {
			_ = a.tg.AnswerCallbackQuery(cq.ID, "This section is unavailable.")
			return
		}
		a.cbHelpPage(cq, helpAdminText)
	case cq.Data == "help_playlist":
		a.cbHelpPage(cq, helpPlaylistText)
	case cq.Data == "help_util":
		a.cbHelpPage(cq, helpUtilText)
	case cq.Data == "go_back":
		a.cbGoBack(cq)
	case cq.Data == "playlist_back":
		if cq.From == nil {
			return
		}
		a.sendPlaylistPage(chatID, 0, cq.From.ID)
	}
}




func (a *App) cmdStart(m *telegram.Message, args string) {
	if a.verifyJoinRequestFromStart(m, args) {
		return
	}
	name := "Music Lover"
	var userID int64
	if m.From != nil {
		userID = m.From.ID
		if m.From.FirstName != "" {
			name = m.From.FirstName
		}
	}
	userLink := fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, userID, htmlEscape(name))
	caption, kb := buildHomeScreen(userLink)
	a.sendHome(m.Chat.ID, caption, kb)
}

func (a *App) cmdPlay(m *telegram.Message, query string) {
	chatID := m.Chat.ID
	if query == "" {
		_, _ = a.tg.SendMessage(chatID, "Usage: /play <song name or link>", nil)
		return
	}

	// Stage 1: a bare snowflake, out immediately so the chat sees the
	// command registered before the search round-trip even starts.
	processing, _ := a.tg.SendMessage(chatID, processingSnowflake, nil)

	result, err := a.yt.Resolve(query)
	if err != nil {
		a.log.Warn("search failed", "chat_id", chatID, "query", query, "err", err)
		a.replaceMessage(chatID, processing,
			"🔍 Couldn't find anything for that. Check the spelling, or paste a link instead?", nil)
		return
	}

	song := queue.Song{Title: result.Title, URL: result.URL, Duration: result.Duration, Thumbnail: result.Thumbnail, Query: query}
	if m.From != nil {
		song.RequesterID = m.From.ID
		song.RequesterName = m.From.FirstName
	}
	position := a.queue.Push(chatID, song)

	if position > 1 {
		// Warm the edge cache now, while the current track is still
		// playing, so this one is a cache hit by the time it comes up
		// instead of a ~10s cold fetch.
		a.precache.Warm(song.URL)
		requester := mentionUser(song.RequesterID, song.RequesterName)
		a.replaceMessage(chatID, processing,
			queueAddedCaption(song.Title, formatTime(iso8601ToSeconds(song.Duration)), requester, position-1),
			queueAddedKeyboard())
		return
	}

	a.startPlayback(chatID, processing, song)
}

// cbAssistantAdded handles the "I've added it" button on the rate-limited
// card: someone has walked an assistant into the group by hand, so the
// cached "not a member here" verdicts are now wrong, and the song that was
// interrupted can be picked up.
func (a *App) cbAssistantAdded(cq *telegram.CallbackQuery) {
	chatID := cq.Message.Chat.ID
	_ = a.tg.AnswerCallbackQuery(cq.ID, "Checking…")

	// Whatever the guard last worked out about this chat, it was worked
	// out before the account was added. Forget it so membership is
	// re-checked rather than answered from a stale "absent".
	a.assistants.Forget(chatID)

	song, ok := a.takePendingPlay(chatID)
	if !ok {
		a.editCard(cq, "<b>✅ ᴛʜᴀɴᴋs</b>\n\nNothing was left waiting — send <code>/play</code> and I'll pick it up from here.", nil)
		return
	}

	// Back onto the queue it goes. If something else is already playing,
	// this belongs behind it rather than cutting in.
	if pos := a.queue.Push(chatID, song); pos > 1 {
		a.editCard(cq, "<b>✅ ᴀᴅᴅᴇᴅ ʙᴀᴄᴋ ᴛᴏ ᴛʜᴇ ǫᴜᴇᴜᴇ</b>\n\n"+
			htmlEscape(oneLineTitle(song.Title))+" will play when the current track finishes.", nil)
		return
	}

	a.editCard(cq, "<b>🎧 ᴘɪᴄᴋɪɴɢ ᴜᴘ ᴡʜᴇʀᴇ ᴡᴇ ʟᴇғᴛ ᴏғғ…</b>", nil)
	processing, _ := a.tg.SendMessage(chatID, processingSnowflake, nil)
	go a.startPlayback(chatID, processing, song)
}

// startPlayback calls play-api for song and updates processing (the
// "searching..." message) into the final now-playing card or an error.
func (a *App) startPlayback(chatID int64, processing *telegram.SentMessage, song queue.Song) {
	// Serialize per chat — see chatlock.go for why (concurrent setups in
	// one chat invalidate each other on play-api's side).
	a.playLocks.Lock(chatID)
	defer a.playLocks.Unlock(chatID)

	// A song that never actually started must not be left at the head of
	// the queue. The caller pushes first and plays second, so a failed
	// setup used to leave the track parked at position 0 with nothing
	// playing it — and every subsequent /play in that chat was then
	// announced as "added to queue" *behind* the phantom instead of
	// starting, until someone ran /stop. Cleaning up here is what stops one
	// failed play from wedging the whole chat.
	//
	// dropOnExit stays true for every failure exit below, and is cleared
	// only on success and on the superseded case — there a newer request
	// legitimately owns the queue now, and this attempt must not touch it.
	dropOnExit := true
	defer func() {
		if !dropOnExit {
			return
		}
		// A failed track must not freeze the rest of a playlist/queue.
		// Remove only this failed head, then immediately try the next item.
		if a.queue.DropCurrent(chatID, song.URL) {
			if next, ok := a.queue.Current(chatID); ok {
				processing, _ := a.tg.SendMessage(chatID,
					fmt.Sprintf("⏭️ Skipping unavailable track and trying <b>%s</b>…", htmlEscape(next.Title)), nil)
				go a.startPlayback(chatID, processing, next)
			}
		}
	}()

	isPremium := a.premium.isPremium(song.RequesterID)
	server := a.router.ServerFor(chatID, isPremium)
	if server == "" {
		a.replaceMessage(chatID, processing, "❌ No playback servers are switched on right now. Support will want to hear about this one.", nil)
		return
	}

	// Stage 2: the search resolved and playback setup is starting — edit
	// the snowflake into the fuller status, so the chat isn't staring at a
	// lone emoji for the whole (potentially slow) join+buffer wait.
	if processing != nil {
		status := processingStatus
		if isPremium {
			status = processingStatusPremium
		}
		_ = a.tg.EditMessageText(chatID, processing.MessageID, status, nil)
	}

	result, err, server := a.playWithFailover(chatID, song, server, isPremium)
	if err != nil {
		// "The assistant isn't in your group" is the one failure the chat
		// can fix itself, so it gets its own message naming the account to
		// add, rather than the generic sanitised error.
		var missing *assistantMissingError
		if errors.As(err, &missing) {
			// Park the song either way: whichever wording the card uses, it
			// offers an "I've added it" button, and that button is only
			// worth anything if there's something to resume.
			a.rememberPendingPlay(chatID, song)
			until, _, allLimited := a.assistants.FloodSummary()
			text, kb := assistantMissingCard(missing, until, allLimited)
			a.replaceMessage(chatID, processing, text, kb)
			return
		}
		a.replaceMessage(chatID, processing, "❌ "+htmlEscape(userFacingError(err.Error())), supportKeyboard())
		return
	}
	if !result.OK && playrouter.IsSuperseded(result.Error) {
		// Another /play for this chat took over while this one was still
		// setting up. That's the newer request winning a race, not a
		// failure — the user who triggered it is already getting their own
		// card. Surfacing it as "❌ Playback failed" (what this used to do)
		// meant a busy chat filled with scary red errors for something
		// entirely normal. Quietly drop the stale attempt's message.
		//
		// The newer request owns the queue now, so this stale attempt must
		// not clean up after itself — doing so would delete the song the
		// winner is about to play.
		dropOnExit = false
		if processing != nil {
			_ = a.tg.DeleteMessage(chatID, processing.MessageID)
		}
		return
	}
	if !result.OK && playrouter.NeedsAssistantRejoin(result.Error) {
		// The assistant isn't in this chat any more — most likely the
		// idle-group sweeper left it after a quiet spell. Re-invite it and
		// retry once, so a group coming back to life just works instead of
		// needing someone to re-add the assistant by hand.
		a.assistants.Forget(chatID) // the cached "it's in there" answer was wrong
		if a.reinviteAssistant(server, chatID) {
			result, err = a.router.Play(server, chatID, song.URL, int(iso8601ToSeconds(song.Duration)))
			if err != nil {
				a.replaceMessage(chatID, processing, "❌ "+htmlEscape(userFacingError(err.Error())), supportKeyboard())
				return
			}
		}
	}
	if !result.OK {
		a.log.Warn("playback failed", "chat_id", chatID, "url", song.URL, "err", result.Error)
		a.replaceMessage(chatID, processing, "❌ "+htmlEscape(userFacingError(result.Error)), supportKeyboard())
		return
	}

	// Playing for real — the song belongs at the head of the queue now.
	dropOnExit = false

	requesterMention := "Someone"
	if song.RequesterID != 0 {
		name := song.RequesterName
		if name == "" {
			name = strconv.FormatInt(song.RequesterID, 10)
		}
		requesterMention = fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, song.RequesterID, htmlEscape(name))
	}
	displayServer := "Premium"
	modeText := "𝐏𝐫𝐞ᴍɪᴜᴍ⚡"
	if !isPremium {
		displayServer = strconv.Itoa(a.router.DisplayIndex(server))
		modeText = "sᴛᴀɴᴅᴀʀᴅ"
	}

	total := iso8601ToSeconds(song.Duration)
	caption := playerCaption(song.Title, requesterMention, displayServer, modeText)
	kb := playerKeyboardFor(song.Title, 0, total, a.autoplayEnabled(chatID))
	card := a.sendPlayerCard(chatID, processing, caption, kb, song.Thumbnail)
	if card != nil {
		a.progress.Start(chatID, card.MessageID, total, a.renderProgress)
	}

	// Only ever after the song someone asked for is already playing, and
	// only once in a long while — see promo.go for the pacing.
	a.promo.MaybeSend(chatID)
}

// playWithFailover tries the assigned server, then moves the chat to a
// different one and tries again if the failure looks like something another
// server could succeed at.
//
// One unhealthy server used to fail every play pinned to it — a dead
// assistant session, or a bad upstream moment, and that chat was stuck even
// though the other four were idle and healthy. Now the chat gets reassigned
// and retried. Returns the server that actually served the request so the
// player card reports the right one.
//
// Deliberately does NOT retry a "superseded" result (a newer /play already
// won — retrying would fight it) or an assistant-not-in-chat error (that's
// handled by re-inviting on the same server, just below).
func (a *App) playWithFailover(chatID int64, song queue.Song, server string, isPremium bool) (*playrouter.PlayResult, error, string) {
	tried := map[string]bool{}
	var lastResult *playrouter.PlayResult
	var lastErr error

	// attempt counts real /play calls, not servers looked at. Skipping a
	// server because its account can't be used costs nothing and shouldn't
	// eat the budget for actually trying to play something — see the guard
	// branch below.
	for attempt := 0; attempt < maxServerAttempts; {
		tried[server] = true

		// Confirm this server's assistant is actually in the group before
		// asking it to play. Without this the server could report success
		// for a chat its account had been removed from, and the bot posted
		// a now-playing card for silence (see assistants.go).
		if gerr := a.assistants.Ensure(chatID, server); gerr != nil {
			lastResult, lastErr = nil, gerr

			// A missing assistant is specific to an account, and a chat
			// that one account can't reach another may already be in — so
			// move rather than give up. Rule out every server running the
			// same account, though: some pairs share one, and retrying the
			// twin fails identically while spending an attempt.
			var missing *assistantMissingError
			if errors.As(gerr, &missing) {
				for _, twin := range a.router.ServersSharingAssistant(missing.ID) {
					tried[twin] = true
				}
			}
			if isPremium {
				break
			}
			next := a.router.Reassign(chatID, tried)
			if next == "" {
				break
			}
			a.log.Warn("assistant unusable for chat, trying another server",
				"chat_id", chatID, "from", server, "to", next, "err", gerr)
			server = next
			// Deliberately no attempt++: nothing was played, and an account
			// sitting out a flood wait shouldn't burn a chat's chances.
			// This walks the whole fleet if it has to, which is what lets
			// a flood-limited account hand its traffic to a free one. It
			// still terminates — tried[] only grows, so Reassign runs out.
			continue
		}

		attempt++
		result, err := a.router.Play(server, chatID, song.URL, int(iso8601ToSeconds(song.Duration)))
		if err == nil && result.OK {
			return result, nil, server
		}
		lastResult, lastErr = result, err

		// These two are resolved on the current server, not by moving.
		if err == nil && (playrouter.IsSuperseded(result.Error) ||
			playrouter.NeedsAssistantRejoin(result.Error)) {
			return result, nil, server
		}

		// Premium chats are pinned to their dedicated server on purpose —
		// moving them off it would silently downgrade the tier.
		if isPremium {
			break
		}

		next := a.router.Reassign(chatID, tried)
		if next == "" {
			break // every server has been tried
		}
		a.log.Warn("play failed, failing over to another server",
			"chat_id", chatID, "from", server, "to", next,
			"err", errText(err, result))
		server = next
	}

	return lastResult, lastErr, server
}

// maxServerAttempts caps how many servers one request will actually try to
// play on before giving up, so a chat can't spend forever walking a broken
// fleet. Servers skipped because their account is unusable don't count
// toward it — those cost nothing and are how traffic moves off a
// flood-limited account onto a free one.
const maxServerAttempts = 3

func errText(err error, result *playrouter.PlayResult) string {
	if err != nil {
		return err.Error()
	}
	if result != nil {
		return result.Error
	}
	return "unknown"
}

// reinviteAssistant adds server's assistant back into chatID after a play
// failed because it wasn't there. Reports whether the join looks like it
// worked, so the caller knows whether retrying the play is worthwhile.
//
// Delegates to the guard so both re-invite paths share one implementation
// — this one used to export (and so revoke) the group's primary invite
// link, while the guard created a single-use one.
func (a *App) reinviteAssistant(server string, chatID int64) bool {
	info, err := a.router.Assistant(server)
	if err != nil {
		a.log.Warn("couldn't identify assistant to re-invite", "chat_id", chatID, "err", err)
		return false
	}
	if err := a.assistants.invite(chatID, server, info.ID); err != nil {
		return false
	}
	a.log.Info("re-invited assistant to chat", "chat_id", chatID)
	return true
}

// sendPlayerCard replicates setup_player_ui's exact send sequence: delete
// the "processing" message, try sending the card as a photo (thumbnail)
// with an HTML caption, and only fall back to a plain text message if
// there's no thumbnail or the photo send fails.
// Returns the sent card so the caller can animate its progress bar.
func (a *App) sendPlayerCard(chatID int64, processing *telegram.SentMessage, caption string, kb telegram.InlineKeyboard, thumbnailURL string) *telegram.SentMessage {
	if processing != nil {
		_ = a.tg.DeleteMessage(chatID, processing.MessageID)
	}
	if thumbnailURL != "" && (strings.HasPrefix(thumbnailURL, "http://") || strings.HasPrefix(thumbnailURL, "https://")) {
		if sent, err := a.tg.SendPhoto(chatID, thumbnailURL, caption, kb); err == nil {
			return sent
		}
	}
	sent, err := a.tg.SendMessage(chatID, caption, kb)
	if err != nil {
		return nil
	}
	return sent
}

// renderProgress redraws the player card's keyboard with the bar advanced
// to elapsed — the callback the progress tracker ticks.
func (a *App) renderProgress(chatID int64, messageID int, elapsed, total float64) error {
	song, _ := a.queue.Current(chatID)
	return a.tg.EditMessageReplyMarkup(chatID, messageID, playerKeyboardFor(song.Title, elapsed, total, a.autoplayEnabled(chatID)))
}

func (a *App) cmdSkip(chatID int64, actor string) {
	a.progress.Stop(chatID)
	server := a.router.ServerFor(chatID, false)
	finished, hadCurrent := a.queue.Current(chatID)
	next, hasNext := a.queue.Advance(chatID)
	if !hasNext && hadCurrent && a.autoplayEnabled(chatID) {
		processing, _ := a.tg.SendMessage(chatID, "🔎 Finding your next track…", nil)
		go a.startAutoplayRecommendation(chatID, finished, processing, actor)
		return
	}
	if !hasNext {
		_ = a.router.Stop(server, chatID)
		_, _ = a.tg.SendMessage(chatID, queueEndedText+byActor(actor), queueEndedKeyboard())
		return
	}
	processing, _ := a.tg.SendMessage(chatID, fmt.Sprintf("⏭ <b>Skipped</b> — playing <b>%s</b>%s", htmlEscape(next.Title), byActor(actor)), nil)
	a.startPlayback(chatID, processing, next)
}

// cmdStopGuarded is /stop as a plain command in a group: it requires the
// caller to be a chat admin. The "stop" inline button is checked separately
// in handleCallback via requireControlAdminCallback.
func (a *App) cmdStopGuarded(m *telegram.Message) {
	if m.Chat.Type == "group" || m.Chat.Type == "supergroup" {
		if m.From == nil {
			return
		}
		ok, err := a.tg.IsAdmin(m.Chat.ID, m.From.ID)
		if err != nil || !ok {
			_, _ = a.tg.SendMessage(m.Chat.ID, "🔒 Admins only, sorry.", nil)
			return
		}
	}
	a.cmdStop(m.Chat.ID, actorOf(m.From))
}

func (a *App) cmdStop(chatID int64, actor string) {
	a.setAutoplayMode(chatID, false, false)
	a.setHitMusicMode(chatID, false)
	a.progress.Stop(chatID)
	server := a.router.ServerFor(chatID, false)
	if err := a.router.Stop(server, chatID); err != nil {
		a.log.Warn("stop failed", "chat_id", chatID, "err", err)
	}
	a.queue.Clear(chatID)
	_, _ = a.tg.SendMessage(chatID, "⏹ <b>Stopped</b> — out of the voice chat, queue wiped."+byActor(actor), nil)
}

func (a *App) cmdPause(chatID int64, actor string) {
	server := a.router.ServerFor(chatID, false)
	if err := a.router.Pause(server, chatID); err != nil {
		a.log.Warn("pause failed", "chat_id", chatID, "err", err)
		_, _ = a.tg.SendMessage(chatID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	_, _ = a.tg.SendMessage(chatID, "⏸ <b>Paused</b>"+byActor(actor), nil)
}

func (a *App) cmdResume(chatID int64, actor string) {
	server := a.router.ServerFor(chatID, false)
	if err := a.router.Resume(server, chatID); err != nil {
		a.log.Warn("resume failed", "chat_id", chatID, "err", err)
		_, _ = a.tg.SendMessage(chatID, "❌ "+htmlEscape(controlError(err.Error())), nil)
		return
	}
	_, _ = a.tg.SendMessage(chatID, "▶️ <b>Resumed</b>"+byActor(actor), nil)
}

func (a *App) cmdQueue(chatID int64) {
	songs := a.queue.List(chatID)
	if len(songs) == 0 {
		_, _ = a.tg.SendMessage(chatID, "📭 Queue's empty. Line something up with <code>/play</code>.", nil)
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🎵 <b>ǫᴜєᴜє</b> · <i>%d track(s)</i>\n<blockquote>", len(songs))
	var kb telegram.InlineKeyboard
	for i, s := range songs {
		marker := strconv.Itoa(i + 1)
		if i == 0 {
			marker = "▶️"
		}
		fmt.Fprintf(&b, "%s  %s", marker, htmlEscape(s.Title))
		if i < len(songs)-1 {
			b.WriteString("\n")
		}
		if i > 0 {
			idx := strconv.Itoa(i)
			kb = append(kb, []telegram.InlineButton{
				{Text: fmt.Sprintf("#%d ▶️ Play Now", i+1), CallbackData: "queue_playnow|" + idx, Style: telegram.StyleSuccess},
				{Text: "🗑 Remove", CallbackData: "queue_remove|" + idx, Style: telegram.StyleDanger},
			})
		}
	}
	b.WriteString("</blockquote>")
	_, _ = a.tg.SendMessage(chatID, b.String(), kb)
}

// cmdClear empties the queue without stopping what's already playing —
// matches the Python bot's /clear and its "🗑 Clear" button.
func (a *App) cmdClear(chatID int64, actor string) {
	current, hadCurrent := a.queue.Current(chatID)
	a.queue.Clear(chatID)
	if hadCurrent {
		// Keep the currently-playing track so /clear only drops what's
		// waiting, rather than silently killing the live stream too.
		a.queue.Push(chatID, current)
	}
	_, _ = a.tg.SendMessage(chatID, "🗑 <b>Queue cleared</b> — whatever's playing keeps going."+byActor(actor), nil)
}

func (a *App) cmdPing(chatID int64) {
	start := time.Now()
	msg, err := a.tg.SendMessage(chatID, "🏓 Pinging…", nil)
	if err != nil {
		return
	}
	latency := time.Since(start)
	uptime := time.Since(a.startedAt).Round(time.Second)
	text := fmt.Sprintf("🏓 <b>Pong!</b>\n❍ <b>Latency:</b> %dms\n❍ <b>Uptime:</b> %s",
		latency.Milliseconds(), uptime)
	_ = a.tg.EditMessageText(chatID, msg.MessageID, text, nil)
}

func (a *App) cmdHelp(chatID int64) {
	_, _ = a.tg.SendMessage(chatID, helpMenuText, helpMenuKeyboard())
}

// progressText reports how far into the current track playback is, for the
// progress button's tap-through alert.
func (a *App) progressText(chatID int64) string {
	song, ok := a.queue.Current(chatID)
	if !ok {
		return "Nothing's playing right now."
	}
	total := iso8601ToSeconds(song.Duration)
	if total <= 0 {
		return song.Title
	}
	return fmt.Sprintf("%s — %s", oneLineTitle(song.Title), formatTime(total))
}

// cbQueuePlayNow handles the queue's "▶️ Play Now" button: moves the
// selected song to play right after whatever's currently playing, then
// skips straight to it — reusing cmdSkip's existing advance-and-play path
// rather than duplicating it.
func (a *App) cbQueuePlayNow(cq *telegram.CallbackQuery) {
	idx := parseQueueIndex(cq.Data)
	if idx <= 0 {
		return
	}
	chatID := cq.Message.Chat.ID
	if _, ok := a.queue.MoveToNext(chatID, idx); !ok {
		return
	}
	a.cmdSkip(chatID, actorOf(cq.From))
}

func (a *App) cbQueueRemove(cq *telegram.CallbackQuery) {
	idx := parseQueueIndex(cq.Data)
	if idx <= 0 {
		return
	}
	chatID := cq.Message.Chat.ID
	if removed, ok := a.queue.RemoveAt(chatID, idx); ok {
		_, _ = a.tg.SendMessage(chatID, "🗑 Removed from queue: <b>"+htmlEscape(removed.Title)+"</b>", nil)
	}
	a.cmdQueue(chatID)
}

func parseQueueIndex(callbackData string) int {
	parts := strings.SplitN(callbackData, "|", 2)
	if len(parts) != 2 {
		return 0
	}
	idx, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0
	}
	return idx
}

// replaceMessage edits `processing` in place if it was actually sent, or
// falls back to sending a new message (e.g. if the initial SendMessage
// itself failed for some reason).
func (a *App) replaceMessage(chatID int64, processing *telegram.SentMessage, text string, kb telegram.InlineKeyboard) {
	if processing != nil {
		if err := a.tg.EditMessageText(chatID, processing.MessageID, text, kb); err == nil {
			return
		}
	}
	_, _ = a.tg.SendMessage(chatID, text, kb)
}

// htmlReplacer is built once; strings.Replacer is safe for concurrent use.
var htmlReplacer = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func htmlEscape(s string) string {
	return htmlReplacer.Replace(s)
}

// notifyOwner routes private messages and group bot mentions/replies to the
// configured inbox. The original message is copied separately so every
// Telegram message type (text, sticker, photo, video, voice, document, etc.)
// is preserved in the inbox.
// notifyOwner forwards private messages to the configured owner inbox.
// Group mentions and replies are already visible in their source group; they
// must not be copied into owner DMs or routed away from the group.
func (a *App) notifyOwner(m *telegram.Message) {
	if m == nil || m.From == nil || m.Chat.Type != "private" {
		return
	}
	if m.From.IsBot || a.isMainOwner(m.From.ID) {
		return
	}

	content := strings.TrimSpace(m.Text)
	if content == "" {
		content = strings.TrimSpace(m.Caption)
	}
	if content == "" {
		content = "(Media or non-text message — original attached below)"
	}

	name := strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)
	if name == "" {
		name = "Unknown"
	}
	var b strings.Builder
	b.WriteString("📩 <b>New Private Message!</b>")
	fmt.Fprintf(&b, "\n\n👤 <b>Name:</b> <a href=\"tg://user?id=%d\">%s</a>", m.From.ID, htmlEscape(name))
	if m.From.Username != "" {
		fmt.Fprintf(&b, "\n🔗 <b>Username:</b> @%s", htmlEscape(m.From.Username))
	}
	fmt.Fprintf(&b, "\n🆔 <b>User ID:</b> <code>%d</code>", m.From.ID)
	b.WriteString("\n\n💬 <b>Message:</b>\n<blockquote>")
	b.WriteString(htmlEscape(content))
	b.WriteString("</blockquote>")

	destinationID := adminUpdatesChatID
	if _, err := a.tg.SendMessage(destinationID, b.String(), nil); err != nil {
		a.log.Warn("private-message notification failed", "destination_id", destinationID, "err", err)
		return
	}
	if m.MessageID != 0 {
		if _, err := a.tg.CopyMessageWithResult(destinationID, m.Chat.ID, m.MessageID); err != nil {
			a.log.Warn("private-message copy failed", "destination_id", destinationID, "message_id", m.MessageID, "err", err)
		}
	}
}

func (a *App) sendMaintenanceReply(m *telegram.Message) {
	key := m.Chat.ID
	if m.From != nil {
		key = m.From.ID
	}

	now := time.Now()

	a.maintenanceMu.Lock()
	last := a.maintenanceLast[key]
	if now.Sub(last) < 30*time.Second {
		a.maintenanceMu.Unlock()
		return
	}
	a.maintenanceLast[key] = now
	a.maintenanceMu.Unlock()

	msg := "💜 <b>ɪsʜɪᴛᴀ ᴍᴜsɪᴄ</b>\n\n" +
		"⚠️ <b>ʙᴏᴛ ɪs ᴄᴜʀʀᴇɴᴛʟʏ ᴏғғʟɪɴᴇ.</b>\n\n" +
		"🔧 We're working on updates and improvements.\n" +
		"⏳ Please try again later.\n\n" +
		"💜 Thank you for your patience!"

	_, _ = a.tg.SendMessage(m.Chat.ID, msg, nil)
}

func (a *App) cmdMaintenance(m *telegram.Message, args string) {
	if !a.requireOwnerPermission(m, "maintenance") {
		return
	}

	switch strings.ToLower(strings.TrimSpace(args)) {
	case "on":
		a.maintenance.Store(true)
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔴 <b>Maintenance Mode ENABLED.</b>", nil)

	case "off":
		a.maintenance.Store(false)

		a.maintenanceMu.Lock()
		a.maintenanceLast = make(map[int64]time.Time)
		a.maintenanceMu.Unlock()

		_, _ = a.tg.SendMessage(m.Chat.ID, "🟢 <b>Maintenance Mode DISABLED.</b>", nil)

	default:
		_, _ = a.tg.SendMessage(m.Chat.ID,
			"Usage:\n<code>/maintenance on</code>\n<code>/maintenance off</code>", nil)
	}
}

func (a *App) cmdOffline(m *telegram.Message, enabled bool) {
	if !a.requireOwnerPermission(m, "maintenance") {
		return
	}

	a.offline.Store(enabled)

	if enabled {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🔴 <b>Bot is now OFF.</b>", nil)
	} else {
		_, _ = a.tg.SendMessage(m.Chat.ID, "🟢 <b>Bot is back ONLINE.</b>", nil)
	}
}

func (a *App) sendOwnerOfflineReply(m *telegram.Message) {
	msg := "💜 <b>ɪsʜɪᴛᴀ ᴍᴜsɪᴄ</b>\n\n" +
		"⚠️ <b>ᴛʜᴇ ʙᴏᴛ ɪs ᴄᴜʀʀᴇɴᴛʟʏ ᴏғғ ʙʏ ᴛʜᴇ ᴏᴡɴᴇʀ.</b>"

	_, _ = a.tg.SendMessage(m.Chat.ID, msg, nil)
}

// isPublicCommand reports whether cmd is available to ordinary users, and
// so should be blocked while the bot is in maintenance or switched off.
// Owner-only commands (/prime, /broadcast, ...) are deliberately absent.
func isPublicCommand(cmd string) bool {
	switch cmd {
	case "/start",
		"/play", "/autoplay", "/jautoplay", "/famplay",
		"/skip", "/next",
		"/stop", "/end",
		"/pause",
		"/resume", "/unpause",
		"/queue",
		"/clear",
		"/ping",
		"/help",
		"/playlist", "/font", "/fonts",
		"/id", "/info", "/report",
		"/ban", "/unban",
		"/kick",
		"/mute", "/unmute", "/tmute":
		return true
	}
	return false
}

const adminPageSize int64 = 10

func (a *App) resolveUserID(value string) (int64, error) {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "@")

	if id, err := strconv.ParseInt(value, 10, 64); err == nil {
		return id, nil
	}

	if a.db == nil {
		return 0, fmt.Errorf("database unavailable")
	}

	return a.db.FindKnownUserByUsername(context.Background(), value)
}

func (a *App) resolvePremiumTarget(value string) (int64, *store.KnownUser, error) {
	value = strings.TrimSpace(value)
	if value == "" || a.db == nil {
		return 0, nil, fmt.Errorf("user not found")
	}

	var id int64
	var chat *telegram.Chat
	if strings.HasPrefix(value, "@") {
		username := strings.TrimPrefix(value, "@")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		foundID, err := a.db.FindKnownUserByUsername(ctx, username)
		cancel()
		if err == nil {
			id = foundID
		} else {
			chat, err = a.tg.GetChatByUsername(username)
			if err != nil || chat == nil {
				return 0, nil, fmt.Errorf("user not found")
			}
			id = chat.ID
		}
	} else {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil || parsed <= 0 {
			return 0, nil, fmt.Errorf("invalid user ID")
		}
		id = parsed
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	known, lookupErr := a.db.FindKnownUserByID(ctx, id)
	cancel()
	if lookupErr == nil && known != nil {
		return id, known, nil
	}
	if chat == nil {
		chat, _ = a.tg.GetChat(id)
	}
	if chat != nil {
		return id, &store.KnownUser{
			UserID: id, FirstName: chat.FirstName,
			LastName: chat.LastName, Username: chat.Username,
		}, nil
	}
	return id, nil, nil
}

func premiumTargetDetails(id int64, user *store.KnownUser) string {
	name := fmt.Sprintf("User %d", id)
	username := ""
	if user != nil {
		fullName := strings.TrimSpace(user.FirstName + " " + user.LastName)
		if fullName != "" {
			name = fullName
		}
		username = strings.TrimPrefix(user.Username, "@")
	}
	out := fmt.Sprintf("👤 <b>User:</b> <a href=\"tg://user?id=%d\">%s</a>\n🆔 <b>User ID:</b> <code>%d</code>",
		id, htmlEscape(name), id)
	if username != "" {
		out += "\n🔗 <b>Username:</b> @" + htmlEscape(username)
	} else {
		out += "\n🔗 <b>Username:</b> Not available"
	}
	return out
}

func (a *App) cmdPrime(m *telegram.Message, args string) {
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Premium database is unavailable.", nil)
		return
	}
	if strings.TrimSpace(args) == "" {
		const help = "<b>💎 Premium Commands</b>\n\n" +
			"<code>/prime &lt;user_id or username&gt;</code> — Enable premium access\n" +
			"<code>/unprime &lt;user_id or username&gt;</code> — Remove premium access\n" +
			"<code>/checkprime &lt;user_id or username&gt;</code> — Check premium status\n" +
			"<code>/primelist</code> — View all premium members"
		_, _ = a.tg.SendMessage(m.Chat.ID, help, nil)
		return
	}
	id, user, err := a.resolvePremiumTarget(args)
	if err != nil || id <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ User not found. Use a saved user ID or @username.", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = a.db.SavePremiumUser(ctx, id, m.From.ID)
	cancel()
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Failed to activate premium: "+htmlEscape(err.Error()), nil)
		return
	}
	if a.premium != nil {
		a.premium.add(id)
	}
	out := "💎✨ <b>PREMIUM ACTIVATED</b>\n\n" + premiumTargetDetails(id, user) +
		"\n\n<blockquote>🌟 <b>Status:</b> 💎 Premium Member\n🚀 <b>Premium access:</b> Enabled</blockquote>"
	_, _ = a.tg.SendMessage(m.Chat.ID, out, nil)
}

func (a *App) cmdUnprime(m *telegram.Message, args string) {
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Premium database is unavailable.", nil)
		return
	}
	id, user, err := a.resolvePremiumTarget(args)
	if err != nil || id <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: /unprime <user_id or username>", nil)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = a.db.RemovePremiumUser(ctx, id)
	cancel()
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "❌ Failed to remove premium: "+htmlEscape(err.Error()), nil)
		return
	}
	if a.premium != nil {
		a.premium.remove(id)
	}
	out := "🌙 <b>PREMIUM REMOVED</b>\n\n" + premiumTargetDetails(id, user) +
		"\n\n<blockquote>✨ <b>Status:</b> Not Premium\n🔒 <b>Premium access:</b> Disabled</blockquote>"
	_, _ = a.tg.SendMessage(m.Chat.ID, out, nil)
}

func (a *App) cmdCheckPrime(m *telegram.Message, args string) {
	id, user, err := a.resolvePremiumTarget(args)
	if err != nil || id <= 0 {
		_, _ = a.tg.SendMessage(m.Chat.ID, "Usage: /checkprime <user_id or username>", nil)
		return
	}
	isPremium := a.premium != nil && a.premium.isPremium(id)
	status := "<blockquote>🌙 <b>Status:</b> Not Premium\n🔒 <b>Premium access:</b> Disabled</blockquote>"
	heading := "💫 <b>PREMIUM STATUS</b>"
	if isPremium {
		status = "<blockquote>💎 <b>Status:</b> Premium Member\n🚀 <b>Premium access:</b> Enabled</blockquote>"
		heading = "💎✨ <b>PREMIUM STATUS</b>"
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, heading+"\n\n"+premiumTargetDetails(id, user)+"\n\n"+status, nil)
}

func (a *App) cmdUsers(m *telegram.Message, args string) {
	a.sendUsersPage(m.Chat.ID, 0)
}

func (a *App) sendUsersPage(chatID int64, page int64) {
	if a.db == nil {
		a.tg.SendMessage(chatID, "💾 <b>Database is unavailable.</b>", nil)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	total, err := a.db.CountKnownUsers(ctx)
	if err != nil {
		a.tg.SendMessage(chatID, "⚠️ <b>Could not load users:</b> "+htmlEscape(err.Error()), nil)
		return
	}

	pages := (total + adminPageSize - 1) / adminPageSize
	if pages == 0 {
		pages = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}

	users, err := a.db.ListKnownUsers(ctx, page*adminPageSize, adminPageSize)
	if err != nil {
		a.tg.SendMessage(chatID, "Could not load users: "+err.Error(), nil)
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Users: %d\nPage: %d/%d\n\n", total, page+1, pages)

	for i, u := range users {
		name := strings.TrimSpace(u.FirstName + " " + u.LastName)
		if name == "" {
			name = "Unknown"
		}

		fmt.Fprintf(&b, "%d. %s\nID: %d", page*adminPageSize+int64(i)+1, name, u.UserID)

		if u.Username != "" {
			fmt.Fprintf(&b, "\nUsername: @%s", u.Username)
		}
		b.WriteString("\n\n")
	}

	if len(users) == 0 {
		b.WriteString("📭 No users found.")
	}

	var kb telegram.InlineKeyboard
	var nav []telegram.InlineButton

	if page > 0 {
		nav = append(nav, telegram.InlineButton{
			Text: "⬅️ Previous",
			CallbackData: fmt.Sprintf("users_page|%d", page-1),
		})
	}
	if page+1 < pages {
		nav = append(nav, telegram.InlineButton{
			Text: "Next ➡️",
			CallbackData: fmt.Sprintf("users_page|%d", page+1),
		})
	}
	if len(nav) > 0 {
		kb = append(kb, nav)
	}

	a.tg.SendMessage(chatID, b.String(), kb)
}

func (a *App) cbUsersPage(cq *telegram.CallbackQuery) {
	parts := strings.SplitN(cq.Data, "|", 2)
	if len(parts) != 2 {
		a.tg.AnswerCallbackQuery(cq.ID, "Invalid page.")
		return
	}

	page, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || page < 0 {
		a.tg.AnswerCallbackQuery(cq.ID, "Invalid page.")
		return
	}

	a.tg.AnswerCallbackQuery(cq.ID, "")
	a.sendUsersPage(cq.Message.Chat.ID, page)
}

func (a *App) cmdPrimeList(m *telegram.Message) {
	if m == nil {
		return
	}
	if a.db == nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "💾 Premium database is unavailable.", nil)
		return
	}
	text, keyboard, err := a.buildPremiumPage(0)
	if err != nil {
		_, _ = a.tg.SendMessage(m.Chat.ID, "⚠️ Couldn't load the premium list.", nil)
		return
	}
	_, _ = a.tg.SendMessage(m.Chat.ID, text, keyboard)
}

func (a *App) buildPremiumPage(page int64) (string, telegram.InlineKeyboard, error) {
	if a.db == nil {
		return "", nil, fmt.Errorf("database unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	users, err := a.db.ListPremiumUsers(ctx)
	if err != nil {
		return "", nil, err
	}
	total := int64(len(users))
	pages := (total + adminPageSize - 1) / adminPageSize
	if pages == 0 {
		pages = 1
	}
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}
	start, end := page*adminPageSize, (page+1)*adminPageSize
	if end > total {
		end = total
	}
	var b strings.Builder
	fmt.Fprintf(&b, "💎 <b>Premium Club</b>\n✨ Members: <b>%d</b>\n📄 Page: <b>%d/%d</b>\n\n", total, page+1, pages)
	for i := start; i < end; i++ {
		userID := users[i]
		known, lookupErr := a.db.FindKnownUserByID(ctx, userID)

		name := "Unknown"
		username := "Not available"
		if lookupErr == nil && known != nil {
			fullName := strings.TrimSpace(known.FirstName + " " + known.LastName)
			if fullName != "" {
				name = fullName
			}
			if known.Username != "" {
				username = "@" + strings.TrimPrefix(known.Username, "@")
			}
		}

		fmt.Fprintf(
			&b,
			"💎 <b>%d.</b> 👤 <b>Name:</b> <a href=\"tg://user?id=%d\">%s</a>\n🔗 <b>Username:</b> %s\n🆔 <b>ID:</b> <code>%d</code>\n\n",
			i+1,
			userID,
			htmlEscape(name),
			htmlEscape(username),
			userID,
		)
	}
	if total == 0 {
		b.WriteString("🌙 No premium members yet.")
	}
	var kb telegram.InlineKeyboard
	var nav []telegram.InlineButton
	if page > 0 {
		nav = append(nav, telegram.InlineButton{Text: "⬅️ Previous", CallbackData: fmt.Sprintf("premium_page|%d", page-1)})
	}
	if page+1 < pages {
		nav = append(nav, telegram.InlineButton{Text: "Next ➡️", CallbackData: fmt.Sprintf("premium_page|%d", page+1)})
	}
	if len(nav) > 0 {
		kb = append(kb, nav)
	}
	return b.String(), kb, nil
}

func (a *App) cbPremiumPage(cq *telegram.CallbackQuery) {
	if cq == nil || cq.Message == nil {
		return
	}
	parts := strings.SplitN(cq.Data, "|", 2)
	if len(parts) != 2 {
		_ = a.tg.AnswerCallbackQuery(cq.ID, "Invalid page.")
		return
	}
	page, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || page < 0 {
		_ = a.tg.AnswerCallbackQuery(cq.ID, "Invalid page.")
		return
	}
	text, keyboard, err := a.buildPremiumPage(page)
	if err != nil {
		_ = a.tg.AnswerCallbackQuery(cq.ID, "Could not load premium users.")
		return
	}
	_ = a.tg.AnswerCallbackQuery(cq.ID, "")
	_ = a.tg.EditMessageText(cq.Message.Chat.ID, cq.Message.MessageID, text, keyboard)
}
