package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/security"
)

// Channel is a notification destination with a plaintext target.
// Target formats: telegram "BOT_TOKEN|CHAT_ID", discord/slack/webhook an https URL.
type Channel struct {
	Type   string `json:"type"`
	Target string `json:"target"`
}

// Valid reports whether the channel has a supported type and a non-empty target.
func (c Channel) Valid() bool {
	return IsSupportedChannelType(c.Type) && strings.TrimSpace(c.Target) != ""
}

// Message is a human-readable notification.
type Message struct {
	Severity   string // critical | warning | info
	Title      string
	Body       string
	IncidentID string
	Target     string
}

// IsSupportedChannelType reports whether Nodos can deliver to this channel type.
func IsSupportedChannelType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "telegram", "discord", "slack", "webhook":
		return true
	}
	return false
}

var reTelegramToken = regexp.MustCompile(`^[0-9]{3,20}:[A-Za-z0-9_-]{20,80}$`)
var reTelegramChat = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{4,64})$`)

// ValidateChannel checks the channel format before it is stored.
func ValidateChannel(c Channel) error {
	typ := strings.ToLower(strings.TrimSpace(c.Type))
	target := strings.TrimSpace(c.Target)
	if !IsSupportedChannelType(typ) {
		return fmt.Errorf("unsupported channel type %q (use telegram, discord, slack, or webhook)", c.Type)
	}
	if target == "" {
		return errors.New("channel target is required")
	}
	if typ == "telegram" {
		parts := strings.SplitN(target, "|", 2)
		if len(parts) != 2 || !reTelegramToken.MatchString(strings.TrimSpace(parts[0])) || !reTelegramChat.MatchString(strings.TrimSpace(parts[1])) {
			return errors.New("telegram target must be BOT_TOKEN|CHAT_ID (for example 123456:ABC...|-1001234567890)")
		}
		return nil
	}
	if _, err := security.ValidateHTTPURL(target, security.AllowPrivateTargets()); err != nil {
		return fmt.Errorf("invalid %s URL: %w", typ, err)
	}
	return nil
}

// ChannelFromEnv reads a default channel from NODOS_NOTIFY_* variables (first match wins).
func ChannelFromEnv() (Channel, bool) {
	for _, item := range []struct{ env, typ string }{
		{"NODOS_NOTIFY_TELEGRAM", "telegram"},
		{"NODOS_NOTIFY_DISCORD", "discord"},
		{"NODOS_NOTIFY_SLACK", "slack"},
		{"NODOS_NOTIFY_WEBHOOK", "webhook"},
	} {
		if v := strings.TrimSpace(os.Getenv(item.env)); v != "" {
			return Channel{Type: item.typ, Target: v}, true
		}
	}
	return Channel{}, false
}

// MaskChannelTarget returns a display hint that never reveals tokens.
func MaskChannelTarget(typ, target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if strings.EqualFold(typ, "telegram") {
		parts := strings.SplitN(target, "|", 2)
		if len(parts) == 2 {
			return "chat " + strings.TrimSpace(parts[1])
		}
		return "telegram (hidden)"
	}
	if i := strings.Index(target, "://"); i >= 0 {
		rest := target[i+3:]
		host := rest
		if j := strings.IndexAny(rest, "/?#"); j >= 0 {
			host = rest[:j]
		}
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		return target[:i+3] + host + "/…"
	}
	return "(hidden)"
}

type notifyJob struct {
	ch  *Channel
	msg Message
}

// Notifier delivers messages asynchronously with retries so alert evaluation never blocks on slow webhooks.
type Notifier struct {
	log *slog.Logger
	// DefaultChannel resolves the instance-wide channel used when a rule has no target.
	DefaultChannel func(ctx context.Context) (Channel, bool)
	// RetryDelays are the waits between attempts; len+1 attempts are made.
	RetryDelays []time.Duration
	// Send delivers one attempt; replaceable in tests.
	Send func(ctx context.Context, ch Channel, msg Message) error

	queue chan notifyJob
}

// NewNotifier builds a notifier whose default channel comes from resolve (may be nil).
func NewNotifier(log *slog.Logger, resolve func(ctx context.Context) (Channel, bool)) *Notifier {
	n := &Notifier{
		log:            log,
		DefaultChannel: resolve,
		RetryDelays:    []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second},
		queue:          make(chan notifyJob, 256),
	}
	n.Send = n.deliver
	return n
}

// HasChannel reports whether a default channel is configured.
func (n *Notifier) HasChannel(ctx context.Context) bool {
	if n == nil || n.DefaultChannel == nil {
		return false
	}
	ch, ok := n.DefaultChannel(ctx)
	return ok && ch.Valid()
}

// Enqueue schedules a message. ch nil (or invalid) means the default channel.
// It returns false when no channel is configured or the queue is full.
func (n *Notifier) Enqueue(ctx context.Context, ch *Channel, msg Message) bool {
	if n == nil {
		return false
	}
	if ch == nil || !ch.Valid() {
		if !n.HasChannel(ctx) {
			n.log.Warn("notification dropped: no channel configured; set one in Settings or NODOS_NOTIFY_*", "title", msg.Title)
			return false
		}
		ch = nil
	}
	select {
	case n.queue <- notifyJob{ch: ch, msg: msg}:
		return true
	default:
		n.log.Error("notification queue full, dropping message", "title", msg.Title)
		return false
	}
}

// Run processes the queue until ctx ends.
func (n *Notifier) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-n.queue:
			n.process(ctx, job)
		}
	}
}

func (n *Notifier) process(ctx context.Context, job notifyJob) {
	var ch Channel
	if job.ch != nil {
		ch = *job.ch
	} else {
		var ok bool
		if n.DefaultChannel != nil {
			ch, ok = n.DefaultChannel(ctx)
		}
		if !ok || !ch.Valid() {
			n.log.Warn("notification dropped: default channel disappeared", "title", job.msg.Title)
			return
		}
	}
	var lastErr error
	for attempt := 0; attempt <= len(n.RetryDelays); attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(n.RetryDelays[attempt-1]):
			}
		}
		sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		lastErr = n.Send(sendCtx, ch, job.msg)
		cancel()
		if lastErr == nil {
			return
		}
		n.log.Warn("notification attempt failed", "channel", ch.Type, "attempt", attempt+1, "err", lastErr)
	}
	n.log.Error("notification failed after retries", "channel", ch.Type, "title", job.msg.Title, "err", lastErr)
}

// SendNow delivers once, synchronously, and returns the error (used by the "send test" button).
func (n *Notifier) SendNow(ctx context.Context, ch Channel, msg Message) error {
	if err := ValidateChannel(ch); err != nil {
		return err
	}
	return n.Send(ctx, ch, msg)
}

// FormatText renders a message for chat channels.
func FormatText(msg Message) string {
	sev := strings.ToUpper(strings.TrimSpace(msg.Severity))
	if sev == "" {
		sev = "INFO"
	}
	text := fmt.Sprintf("[Nodos %s] %s", sev, strings.TrimSpace(msg.Title))
	if body := strings.TrimSpace(msg.Body); body != "" {
		text += "\n" + body
	}
	return text
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func (n *Notifier) deliver(ctx context.Context, ch Channel, msg Message) error {
	typ := strings.ToLower(strings.TrimSpace(ch.Type))
	target := strings.TrimSpace(ch.Target)
	text := FormatText(msg)
	targetURL := target
	var body []byte

	switch typ {
	case "telegram":
		parts := strings.SplitN(target, "|", 2)
		if len(parts) != 2 || !reTelegramToken.MatchString(strings.TrimSpace(parts[0])) {
			return errors.New("telegram target must be BOT_TOKEN|CHAT_ID")
		}
		targetURL = "https://api.telegram.org/bot" + strings.TrimSpace(parts[0]) + "/sendMessage"
		body, _ = json.Marshal(map[string]any{"chat_id": strings.TrimSpace(parts[1]), "text": truncateRunes(text, 4000), "disable_web_page_preview": true})
	case "discord":
		body, _ = json.Marshal(map[string]string{"content": truncateRunes(text, 1900)})
	case "slack":
		body, _ = json.Marshal(map[string]string{"text": truncateRunes(text, 3900)})
	case "webhook":
		body, _ = json.Marshal(map[string]any{
			"source":      "nodos",
			"severity":    msg.Severity,
			"title":       msg.Title,
			"details":     msg.Body,
			"incident_id": msg.IncidentID,
			"target":      msg.Target,
			"text":        text,
			"sent_at":     time.Now().UTC(),
		})
	default:
		return fmt.Errorf("unsupported channel type %q", ch.Type)
	}

	allowPrivate := security.AllowPrivateTargets()
	if _, err := security.ValidateHTTPURL(targetURL, allowPrivate); err != nil {
		return fmt.Errorf("blocked by SSRF policy: %w", err)
	}
	client := security.NewSafeHTTPClient(8*time.Second, allowPrivate)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Nodos-Notifier/1.0")
	resp, err := client.Do(req)
	if err != nil {
		// Never echo the URL: Telegram tokens live in the path.
		return errors.New("request failed: " + redactURLError(err.Error(), targetURL))
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("channel returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}

func redactURLError(msg, rawURL string) string {
	if rawURL == "" {
		return msg
	}
	return strings.ReplaceAll(msg, rawURL, "<channel-url>")
}
