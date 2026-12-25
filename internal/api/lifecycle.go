package api

import (
	"context"
	"strings"
	"time"

	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/store"
)

// Start runs one-time migrations and launches every background worker. It returns immediately;
// workers stop when ctx is cancelled.
func (s *Server) Start(ctx context.Context) {
	s.baseCtx = ctx

	if n, err := s.store.FailStaleDeployments(ctx); err != nil {
		s.log.Warn("could not close stale deployments", "err", err)
	} else if n > 0 {
		s.log.Warn("marked deployments interrupted by a restart as failed", "count", n)
	}
	if err := s.store.SeedAlertRulesV2(ctx); err != nil {
		s.log.Warn("could not seed maintenance alert rules", "err", err)
	}
	if err := s.store.SeedAlertRulesV3(ctx); err != nil {
		s.log.Warn("could not seed security alert rules", "err", err)
	}
	s.sealLegacyRuleTargets(ctx)
	s.refreshWeakAdminFlag(ctx)

	if !s.notifier.HasChannel(ctx) {
		s.log.Warn("no notification channel configured: alerts only appear in the dashboard. Set one in Settings or with NODOS_NOTIFY_TELEGRAM / NODOS_NOTIFY_DISCORD / NODOS_NOTIFY_SLACK / NODOS_NOTIFY_WEBHOOK")
	}

	go s.notifier.Run(ctx)
	go s.evaluator.Run(ctx)
	go s.checker.Run(ctx)
	go monitor.StartRetentionWorker(ctx, s.store, s.auditLogDays, s.log)
	go s.runEveryMinute(ctx, "backup scheduler", s.runScheduledBackups)
	go s.runEveryMinute(ctx, "maintenance scheduler", s.runMaintenanceSchedules)
}

func (s *Server) bgCtx() context.Context {
	if s.baseCtx != nil {
		return s.baseCtx
	}
	return context.Background()
}

// runEveryMinute calls fn shortly after start and then at every minute boundary.
func (s *Server) runEveryMinute(ctx context.Context, name string, fn func(context.Context, time.Time)) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second):
	}
	for {
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					s.log.Error("background job panicked", "job", name, "panic", rec)
				}
			}()
			fn(ctx, time.Now())
		}()
		next := time.Now().Truncate(time.Minute).Add(time.Minute + 2*time.Second)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
	}
}

// runMaintenanceSchedules runs the periodic project audit and the daily digest.
func (s *Server) runMaintenanceSchedules(ctx context.Context, now time.Time) {
	s.runScheduledAudits(ctx, now)
	s.maybeSendDigest(ctx, now)
}

// sealLegacyRuleTargets encrypts alert rule channel targets stored in plaintext by older versions.
func (s *Server) sealLegacyRuleTargets(ctx context.Context) {
	rules, err := s.store.ListAlertRules(ctx)
	if err != nil {
		return
	}
	for _, r := range rules {
		t := strings.TrimSpace(r.ChannelTarget)
		if t == "" || strings.HasPrefix(t, sealedPrefix) {
			continue
		}
		sealed, err := s.sealSecret(t)
		if err != nil {
			s.log.Warn("could not encrypt legacy alert channel", "rule", r.Name, "err", err)
			continue
		}
		if err := s.store.UpdateAlertRuleChannel(ctx, r.ID, r.ChannelType, sealed); err != nil {
			s.log.Warn("could not store encrypted alert channel", "rule", r.Name, "err", err)
		}
	}
}

// refreshWeakAdminFlag records whether any owner/admin still uses the published legacy password.
func (s *Server) refreshWeakAdminFlag(ctx context.Context) {
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return
	}
	weak := false
	for _, u := range users {
		if (u.Role == "owner" || u.Role == "admin") && auth.VerifyPassword(store.LegacyDefaultAdminPassword, u.PasswordHash) {
			weak = true
			break
		}
	}
	s.weakAdmin.Store(weak)
	if weak {
		s.log.Warn("an owner/admin account still uses the published default password; change it in Account Security")
	}
}
