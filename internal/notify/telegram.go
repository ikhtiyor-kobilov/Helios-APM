package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sirius-io/sirius/internal/i18n"
	"github.com/sirius-io/sirius/internal/netguard"
)

// Telegram, the channel that works on the device an engineer actually has at
// three in the morning.
//
// Two halves live here: the sender, which posts a message with inline buttons,
// and the poller, which reads what people tapped. The poller uses getUpdates
// rather than a webhook because a webhook needs an inbound port, a public DNS
// name and a certificate — three things a self-hosted install behind NAT or a
// corporate firewall cannot assume, and each of them a reason for somebody to
// give up before their first alert.

// TelegramAPI is the default base URL. It is a variable so a test can point the
// sender at an httptest server without a proxy.
const TelegramAPI = "https://api.telegram.org"

// TelegramSender posts messages to a chat.
type TelegramSender struct {
	client  *http.Client
	baseURL string
}

// TelegramOptions configures the sender and the poller.
type TelegramOptions struct {
	Client  *http.Client
	BaseURL string
}

func NewTelegramSender(opts TelegramOptions) *TelegramSender {
	return &TelegramSender{client: httpClient(opts.Client), baseURL: baseURL(opts.BaseURL)}
}

func (t *TelegramSender) Kind() string { return KindTelegram }

// Send posts one message. The buttons are inline, so acknowledging does not
// require leaving the chat, and Open is a URL button the phone handles itself.
func (t *TelegramSender) Send(ctx context.Context, channel Channel, message Message) error {
	token, chatID := channel.Setting("bot_token"), channel.Setting("chat_id")
	if token == "" || chatID == "" {
		return fmt.Errorf("%w: this channel needs a bot_token and a chat_id", ErrPermanent)
	}

	payload := map[string]any{
		"chat_id": chatID,
		"text":    telegramText(message),
		// HTML rather than Markdown: a service name with an underscore in it —
		// which is most of them — turns Markdown parsing into an error the
		// sender cannot see coming.
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
		"disable_notification":     quiet(message),
	}
	if keyboard := telegramKeyboard(message); keyboard != nil {
		payload["reply_markup"] = map[string]any{"inline_keyboard": keyboard}
	}
	if threadID := channel.Setting("message_thread_id"); threadID != "" {
		payload["message_thread_id"] = threadID
	}

	return t.call(ctx, token, "sendMessage", payload, nil)
}

// quiet says a message arrives without a sound. Only a critical alert that is
// still going on is worth one: a chat that rings for a warning or an all-clear
// is a chat people mute, and then nothing rings.
func quiet(message Message) bool {
	return message.Resolved || message.Severity == "warning" || message.Severity == "info"
}

// Telegram has no fonts to choose, only a few styles, so the message is set
// with those: a bold title and labels, code in monospace, evidence in a quote.
var (
	// codeSpan is what a message marks as code, in backticks.
	codeSpan = regexp.MustCompile("`([^`\n]+)`")
	// label is a line's name, "Limit:". It is short and has no comma or full
	// stop, which a sentence with a colon in it does.
	label = regexp.MustCompile("(?m)^((?:&gt; |• )?)([^\\s•&][^:.,`\n]{1,40}:)( |$)")
	// quotation is a run of lines marked by Quote, after escaping.
	quotation = regexp.MustCompile(`(?m)(?:^&gt; .*\n?)+`)
)

// telegramText renders the message body. Telegram caps a message at 4096
// characters, and a truncated message that says so is better than one the API
// refuses whole.
func telegramText(message Message) string {
	var b strings.Builder
	b.WriteString("<b>")
	b.WriteString(escapeHTML(message.Title))
	b.WriteString("</b>\n")
	// Cut before the markup is added: a cut through a tag or a character is a
	// message Telegram refuses.
	body := []rune(message.Body)
	const limit = 3500
	if len(body) > limit {
		body = append(body[:limit], []rune("\n…")...)
	}
	text := label.ReplaceAllString(escapeHTML(string(body)), "$1<b>$2</b>$3")
	text = codeSpan.ReplaceAllString(text, "<code>$1</code>")
	text = quotation.ReplaceAllStringFunc(text, func(run string) string {
		lines := strings.ReplaceAll("\n"+strings.TrimSuffix(run, "\n"), "\n&gt; ", "\n")
		return "<blockquote>" + lines[1:] + "</blockquote>" + run[len(strings.TrimSuffix(run, "\n")):]
	})
	b.WriteString(text)
	return b.String()
}

// telegramKeyboard puts what acts on the alert on one row and the links into
// the console on the next, so neither is squeezed to an ellipsis.
func telegramKeyboard(message Message) [][]map[string]string {
	var actions, links []map[string]string
	for _, button := range message.Buttons {
		if button.Action == ActionOpen {
			links = append(links, map[string]string{"text": button.Label, "url": button.Data})
			continue
		}
		// Callback data is limited to 64 bytes, which is why a fingerprint is
		// sixteen characters rather than a full digest.
		actions = append(actions, map[string]string{
			"text":          button.Label,
			"callback_data": string(button.Action) + ":" + button.Data,
		})
	}
	var rows [][]map[string]string
	for _, row := range [][]map[string]string{actions, links} {
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

// call performs one Bot API request and reads Telegram's own error out of the
// response, which is where the useful message lives — the HTTP status is 400
// for both "chat not found" and "message is too long".
func (t *TelegramSender) call(ctx context.Context, token, method string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("telegram: encode %s: %w", method, err)
	}

	endpoint := fmt.Sprintf("%s/bot%s/%s", t.baseURL, url.PathEscape(token), method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("telegram: %s: %w", method, netguard.HideURL(err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		// The bot token is part of the address, and this error is stored with
		// the delivery and shown on the console.
		return fmt.Errorf("telegram: %s: %w", method, netguard.HideURL(err))
	}
	defer resp.Body.Close()

	var envelope struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		ErrorCode   int             `json:"error_code"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return fmt.Errorf("telegram: %s: decode response: %w", method, err)
	}
	if !envelope.OK {
		// 401 and 403 mean the token is wrong or the bot was removed from the
		// chat. Retrying cannot fix either, and doing so three times per alert
		// turns one misconfiguration into a rate limit.
		if envelope.ErrorCode == http.StatusUnauthorized || envelope.ErrorCode == http.StatusForbidden {
			return fmt.Errorf("%w: telegram refused: %s", ErrPermanent, envelope.Description)
		}
		return fmt.Errorf("telegram: %s: %s", method, envelope.Description)
	}
	if out != nil && len(envelope.Result) > 0 {
		return json.Unmarshal(envelope.Result, out)
	}
	return nil
}

// --- callbacks ---------------------------------------------------------------

// CallbackHandler is what a tap on a button reaches. It is implemented by the
// alerting runner, which is the thing that knows what a fingerprint means.
type CallbackHandler interface {
	// Acknowledge stops escalation for this alert. by is a human-readable
	// label for whoever tapped, which for Telegram is their Telegram name —
	// never a SIRIUS account, because nothing proved they are one.
	Acknowledge(ctx context.Context, fingerprint, by string) error
	// Silence suppresses the alert for a while.
	Silence(ctx context.Context, fingerprint, by string, d time.Duration) error
}

// TelegramPoller reads updates and applies the taps.
type TelegramPoller struct {
	sender  *TelegramSender
	channel Channel
	handler CallbackHandler
	logger  *slog.Logger
	// language is what a tap is answered in, the messages' own.
	language func(context.Context) string
	offset   int64
	// timeout is the long-poll duration handed to Telegram. Thirty seconds
	// means one request every half minute while nothing happens, rather than a
	// request per second.
	timeout time.Duration
}

// SilenceFromButton is how long the Silence button suppresses an alert. An hour
// is long enough to finish the deploy that caused it and short enough that
// nobody forgets it was silenced.
const SilenceFromButton = time.Hour

func NewTelegramPoller(sender *TelegramSender, channel Channel, handler CallbackHandler, logger *slog.Logger, language func(context.Context) string) *TelegramPoller {
	if logger == nil {
		logger = slog.Default()
	}
	return &TelegramPoller{
		sender: sender, channel: channel, handler: handler,
		logger: logger, timeout: 30 * time.Second, language: language,
	}
}

// Run polls until the context ends. It is one goroutine per Telegram channel,
// started by the runner.
func (p *TelegramPoller) Run(ctx context.Context) {
	for {
		if err := p.poll(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			p.logger.Warn("telegram poll failed", "channel", p.channel.Name, "error", err)
			// A failing poll backs off, so a bad token does not become a
			// request per second for as long as the process runs.
			select {
			case <-ctx.Done():
				return
			case <-time.After(15 * time.Second):
			}
		}
		if ctx.Err() != nil {
			return
		}
	}
}

type telegramUpdate struct {
	UpdateID      int64 `json:"update_id"`
	CallbackQuery *struct {
		ID   string `json:"id"`
		From struct {
			Username  string `json:"username"`
			FirstName string `json:"first_name"`
		} `json:"from"`
		Data    string `json:"data"`
		Message *struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID int64 `json:"id"`
			} `json:"chat"`
			Text string `json:"text"`
			// Entities and ReplyMarkup are sent back as they came, so an edit
			// keeps the message's formatting and its links.
			Entities    json.RawMessage `json:"entities"`
			ReplyMarkup struct {
				InlineKeyboard [][]map[string]any `json:"inline_keyboard"`
			} `json:"reply_markup"`
		} `json:"message"`
	} `json:"callback_query"`
}

func (p *TelegramPoller) poll(ctx context.Context) error {
	token := p.channel.Setting("bot_token")
	if token == "" {
		return fmt.Errorf("%w: this channel has no bot_token", ErrPermanent)
	}

	// The request outlives the long poll by a margin, so a timeout here is a
	// real network failure rather than Telegram waiting as it was asked to.
	pollCtx, cancel := context.WithTimeout(ctx, p.timeout+15*time.Second)
	defer cancel()

	var updates []telegramUpdate
	err := p.sender.call(pollCtx, token, "getUpdates", map[string]any{
		"offset":          p.offset,
		"timeout":         int(p.timeout.Seconds()),
		"allowed_updates": []string{"callback_query"},
	}, &updates)
	if err != nil {
		return err
	}

	for _, update := range updates {
		// The offset is advanced whether or not the update was understood: an
		// update that cannot be handled must not be replayed forever.
		if update.UpdateID >= p.offset {
			p.offset = update.UpdateID + 1
		}
		if update.CallbackQuery == nil {
			continue
		}
		p.handle(ctx, token, update)
	}
	return nil
}

func (p *TelegramPoller) handle(ctx context.Context, token string, update telegramUpdate) {
	query := update.CallbackQuery
	action, fingerprint, ok := strings.Cut(query.Data, ":")
	if !ok {
		return
	}

	who := query.From.Username
	if who == "" {
		who = query.From.FirstName
	}
	// Prefixed, and honestly: this is a Telegram identity, not a SIRIUS
	// account, and the audit log should not imply otherwise.
	actor := "telegram:" + who

	lang := i18n.EN
	if p.language != nil {
		if parsed, ok := i18n.Parse(p.language(ctx)); ok {
			lang = parsed
		}
	}

	var (
		err    error
		notice string
	)
	switch Action(action) {
	case ActionAck:
		err = p.handler.Acknowledge(ctx, fingerprint, actor)
		notice = i18n.Text(lang, "notify.took", "who", who)
	case ActionSilence:
		err = p.handler.Silence(ctx, fingerprint, actor, SilenceFromButton)
		notice = i18n.Text(lang, "notify.silenced", "who", who)
	default:
		return
	}
	if err != nil {
		p.logger.Warn("telegram action failed", "action", action, "error", err)
		notice = i18n.Text(lang, "notify.actionFailed")
	}

	// Answering the callback is what stops the button spinning on the phone.
	if err := p.sender.call(ctx, token, "answerCallbackQuery", map[string]any{
		"callback_query_id": query.ID, "text": notice,
	}, nil); err != nil {
		p.logger.Warn("telegram callback could not be answered", "error", err)
	}

	// The message is edited in place rather than replied to, so a group chat
	// shows who took the alert instead of accumulating a thread under it.
	if query.Message != nil {
		edit := map[string]any{
			"chat_id":    query.Message.Chat.ID,
			"message_id": query.Message.MessageID,
			"text":       query.Message.Text + "\n\n" + notice,
		}
		if len(query.Message.Entities) > 0 {
			edit["entities"] = query.Message.Entities
		}
		// A tap that failed can be tried again; one that worked is done, and
		// only the links stay.
		keyboard := query.Message.ReplyMarkup.InlineKeyboard
		if err == nil {
			keyboard = linkRows(keyboard)
		}
		if len(keyboard) > 0 {
			edit["reply_markup"] = map[string]any{"inline_keyboard": keyboard}
		}
		if err := p.sender.call(ctx, token, "editMessageText", edit, nil); err != nil {
			p.logger.Debug("telegram message could not be edited", "error", err)
		}
	}
}

// linkRows is a keyboard with only its links left.
func linkRows(rows [][]map[string]any) [][]map[string]any {
	var kept [][]map[string]any
	for _, row := range rows {
		links := slices.DeleteFunc(slices.Clone(row), func(b map[string]any) bool { return b["url"] == nil })
		if len(links) > 0 {
			kept = append(kept, links)
		}
	}
	return kept
}

// --- shared http --------------------------------------------------------------

func httpClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	// No global timeout: the long poll legitimately takes thirty seconds, and
	// the per-request context carries the bound instead.
	return netguard.Client(0)
}

func baseURL(raw string) string {
	if raw == "" {
		return TelegramAPI
	}
	return strings.TrimRight(raw, "/")
}

func escapeHTML(s string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return replacer.Replace(s)
}

// --- supervision ---------------------------------------------------------------

// ChannelSource is where the supervisor reads the current channel list.
type ChannelSource interface {
	Channels(ctx context.Context) ([]Channel, error)
}

// TelegramSupervisor keeps one poller running per enabled Telegram channel.
//
// It reconciles rather than starting pollers once at boot, because a channel
// added from the console must start working without a restart — an operator who
// has just configured a bot and is told to restart the server assumes they
// configured it wrong.
type TelegramSupervisor struct {
	source   ChannelSource
	sender   *TelegramSender
	handler  CallbackHandler
	logger   *slog.Logger
	language func(context.Context) string
	interval time.Duration

	running map[int64]context.CancelFunc
}

func NewTelegramSupervisor(source ChannelSource, sender *TelegramSender, handler CallbackHandler, logger *slog.Logger, language func(context.Context) string) *TelegramSupervisor {
	if logger == nil {
		logger = slog.Default()
	}
	return &TelegramSupervisor{
		source: source, sender: sender, handler: handler, logger: logger, language: language,
		interval: time.Minute, running: map[int64]context.CancelFunc{},
	}
}

// Run reconciles until the context ends.
func (s *TelegramSupervisor) Run(ctx context.Context) {
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	s.reconcile(ctx)
	for {
		select {
		case <-ctx.Done():
			for _, stop := range s.running {
				stop()
			}
			return
		case <-ticker.C:
			s.reconcile(ctx)
		}
	}
}

func (s *TelegramSupervisor) reconcile(ctx context.Context) {
	channels, err := s.source.Channels(ctx)
	if err != nil {
		s.logger.Warn("telegram channels could not be read", "error", err)
		return
	}

	wanted := make(map[int64]Channel, len(channels))
	for _, channel := range channels {
		if channel.Kind == KindTelegram && channel.Enabled && channel.Setting("bot_token") != "" {
			wanted[channel.ID] = channel
		}
	}

	for id, stop := range s.running {
		if _, ok := wanted[id]; !ok {
			stop()
			delete(s.running, id)
			s.logger.Info("stopped listening for taps on a telegram channel", "channel", id)
		}
	}
	for id, channel := range wanted {
		if _, ok := s.running[id]; ok {
			continue
		}
		pollCtx, cancel := context.WithCancel(ctx)
		s.running[id] = cancel
		go NewTelegramPoller(s.sender, channel, s.handler, s.logger, s.language).Run(pollCtx)
		s.logger.Info("listening for taps on a telegram channel", "channel", channel.Name)
	}
}
