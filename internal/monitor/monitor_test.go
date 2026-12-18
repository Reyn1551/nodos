package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestParseCronAndNext(t *testing.T) {
	loc := time.UTC
	cases := []struct {
		expr string
		from time.Time
		want time.Time
	}{
		{"0 3 * * *", time.Date(2026, 1, 1, 2, 59, 0, 0, loc), time.Date(2026, 1, 1, 3, 0, 0, 0, loc)},
		{"0 3 * * *", time.Date(2026, 1, 1, 3, 0, 0, 0, loc), time.Date(2026, 1, 2, 3, 0, 0, 0, loc)},
		{"*/15 * * * *", time.Date(2026, 1, 1, 10, 7, 30, 0, loc), time.Date(2026, 1, 1, 10, 15, 0, 0, loc)},
		{"30 2 * * 1-5", time.Date(2026, 1, 3, 12, 0, 0, 0, loc), time.Date(2026, 1, 5, 2, 30, 0, 0, loc)}, // Sat -> Mon
		{"0 0 1 * *", time.Date(2026, 1, 15, 0, 0, 0, 0, loc), time.Date(2026, 2, 1, 0, 0, 0, 0, loc)},
		{"@weekly", time.Date(2026, 1, 1, 0, 0, 0, 0, loc), time.Date(2026, 1, 4, 0, 0, 0, 0, loc)},
		{"0 0 * * 7", time.Date(2026, 1, 1, 0, 0, 0, 0, loc), time.Date(2026, 1, 4, 0, 0, 0, 0, loc)},
		// Vixie cron: day-of-month OR day-of-week when both are restricted (13th or a Friday).
		{"0 0 13 * 5", time.Date(2026, 1, 1, 0, 0, 0, 0, loc), time.Date(2026, 1, 2, 0, 0, 0, 0, loc)},
		{"0 12 29 2 *", time.Date(2026, 1, 1, 0, 0, 0, 0, loc), time.Date(2028, 2, 29, 12, 0, 0, 0, loc)},
		{"5,10 1 * * *", time.Date(2026, 1, 1, 1, 6, 0, 0, loc), time.Date(2026, 1, 1, 1, 10, 0, 0, loc)},
	}
	for _, c := range cases {
		s, err := ParseCron(c.expr)
		if err != nil {
			t.Fatalf("ParseCron(%q): %v", c.expr, err)
		}
		got, ok := s.Next(c.from)
		if !ok || !got.Equal(c.want) {
			t.Errorf("Next(%q, %s) = %s, %v; want %s", c.expr, c.from, got, ok, c.want)
		}
		if !s.Matches(c.want) {
			t.Errorf("Matches(%q, %s) = false", c.expr, c.want)
		}
	}

	for _, bad := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "*/0 * * * *", "a * * * *", "5-1 * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("ParseCron(%q) should fail", bad)
		}
	}

	if _, ok := mustCron(t, "0 0 31 2 *").Next(time.Date(2026, 1, 1, 0, 0, 0, 0, loc)); ok {
		t.Error("Feb 31 should never match")
	}
}

func TestCronDueSince(t *testing.T) {
	s := mustCron(t, "0 3 * * *")
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	if !s.DueSince(day.Add(2*time.Hour), day.Add(3*time.Hour)) {
		t.Error("03:00 lies in (02:00, 03:00]")
	}
	if s.DueSince(day.Add(3*time.Hour), day.Add(4*time.Hour)) {
		t.Error("nothing is due in (03:00, 04:00]")
	}
	// A server that was down over the scheduled minute still catches up.
	if !s.DueSince(day.Add(-time.Hour), day.Add(10*time.Hour)) {
		t.Error("missed run should be due")
	}
}

func mustCron(t *testing.T, expr string) *CronSchedule {
	t.Helper()
	s, err := ParseCron(expr)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestForecastDaysUntil(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var pts []SamplePoint
	// Disk grows 1 percentage point per day, sampled hourly for 2 days, from 80%.
	for h := 0; h <= 48; h++ {
		pts = append(pts, SamplePoint{Time: start.Add(time.Duration(h) * time.Hour), Value: 80 + float64(h)/24})
	}
	days, ok := ForecastDaysUntil(pts, 100, 30, 6*time.Hour)
	if !ok || days < 17.9 || days > 18.1 {
		t.Fatalf("expected ~18 days, got %v %v", days, ok)
	}
	if _, ok := ForecastDaysUntil(pts[:10], 100, 30, 6*time.Hour); ok {
		t.Error("too few points must not forecast")
	}
	flat := make([]SamplePoint, 40)
	for i := range flat {
		flat[i] = SamplePoint{Time: start.Add(time.Duration(i) * time.Hour), Value: 50}
	}
	if _, ok := ForecastDaysUntil(flat, 100, 30, 6*time.Hour); ok {
		t.Error("flat usage must not forecast")
	}
	full := []SamplePoint{}
	for i := 0; i < 40; i++ {
		full = append(full, SamplePoint{Time: start.Add(time.Duration(i) * time.Hour), Value: 99 + float64(i)/10})
	}
	if d, ok := ForecastDaysUntil(full, 100, 30, 6*time.Hour); !ok || d != 0 {
		t.Errorf("already past the limit should give 0 days, got %v %v", d, ok)
	}
}

func TestValidateChannelAndMask(t *testing.T) {
	t.Setenv("NODOS_ALLOW_PRIVATE_TARGETS", "")
	good := []Channel{
		{Type: "telegram", Target: "123456789:AAH-abcdefghijklmnopqrstuvwxyz012345|-1001234567"},
		{Type: "discord", Target: "https://discord.com/api/webhooks/1/abc"},
		{Type: "slack", Target: "https://hooks.slack.com/services/T/B/X"},
	}
	for _, c := range good {
		if err := ValidateChannel(c); err != nil {
			t.Errorf("ValidateChannel(%+v): %v", c, err)
		}
	}
	bad := []Channel{
		{Type: "telegram", Target: "not-a-token|1"},
		{Type: "telegram", Target: "123456789:AAH-abcdefghijklmnopqrstuvwxyz012345"},
		{Type: "webhook", Target: "http://169.254.169.254/latest"},
		{Type: "webhook", Target: "file:///etc/passwd"},
		{Type: "pager", Target: "https://example.com"},
	}
	for _, c := range bad {
		if err := ValidateChannel(c); err == nil {
			t.Errorf("ValidateChannel(%+v) should fail", c)
		}
	}
	masked := MaskChannelTarget("telegram", good[0].Target)
	if strings.Contains(masked, "abcdefghijklmnop") {
		t.Errorf("telegram token leaked in mask: %s", masked)
	}
	masked = MaskChannelTarget("discord", good[1].Target)
	if strings.Contains(masked, "/1/abc") {
		t.Errorf("webhook secret path leaked in mask: %s", masked)
	}
}

func TestNotifierDeliversWebhookAndRetries(t *testing.T) {
	t.Setenv("NODOS_ALLOW_PRIVATE_TARGETS", "true")
	var calls atomic.Int32
	var mu sync.Mutex
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		mu.Lock()
		_ = json.NewDecoder(r.Body).Decode(&got)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	ch := Channel{Type: "webhook", Target: ts.URL + "/hook"}
	n := NewNotifier(discardLog(), func(context.Context) (Channel, bool) { return ch, true })
	n.RetryDelays = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.Run(ctx)

	if !n.Enqueue(ctx, nil, Message{Severity: "critical", Title: "disk almost full", Body: "node-1"}) {
		t.Fatal("enqueue failed")
	}
	deadline := time.Now().Add(3 * time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected one failed and one good attempt, got %d calls", calls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if got["title"] != "disk almost full" || got["severity"] != "critical" {
		t.Fatalf("unexpected webhook payload: %v", got)
	}
}

func TestNotifierWithoutChannelDrops(t *testing.T) {
	n := NewNotifier(discardLog(), func(context.Context) (Channel, bool) { return Channel{}, false })
	if n.Enqueue(context.Background(), nil, Message{Title: "x"}) {
		t.Fatal("enqueue without a channel must report false")
	}
	if n.HasChannel(context.Background()) {
		t.Fatal("HasChannel must be false")
	}
}

func TestNotifierSendNowRedactsAndRejectsNon2xx(t *testing.T) {
	t.Setenv("NODOS_ALLOW_PRIVATE_TARGETS", "true")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("bad token"))
	}))
	defer ts.Close()
	n := NewNotifier(discardLog(), nil)
	err := n.SendNow(context.Background(), Channel{Type: "slack", Target: ts.URL + "/secret-path"}, Message{Title: "test"})
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 error, got %v", err)
	}

	// Connection errors must not echo the URL (Telegram puts the token in it).
	ts.Close()
	err = n.SendNow(context.Background(), Channel{Type: "webhook", Target: ts.URL + "/secret-path"}, Message{Title: "test"})
	if err == nil || strings.Contains(err.Error(), "secret-path") {
		t.Fatalf("expected redacted connection error, got %v", err)
	}

	n.Send = func(context.Context, Channel, Message) error { return errors.New("boom") }
	if err := n.SendNow(context.Background(), Channel{Type: "webhook", Target: "ftp://x"}, Message{}); err == nil || err.Error() == "boom" {
		t.Fatal("SendNow must validate the channel before sending")
	}
}

func TestFormatText(t *testing.T) {
	txt := FormatText(Message{Severity: "warning", Title: " Backup failed ", Body: "db main"})
	if txt != "[Nodos WARNING] Backup failed\ndb main" {
		t.Fatalf("unexpected text %q", txt)
	}
}
