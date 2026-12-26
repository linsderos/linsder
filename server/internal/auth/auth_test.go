package auth

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
)

const week = 7 * 24 * time.Hour

// at gives a service whose clock and running time the test sets.
func at(t *testing.T, cfg *config.Manager, wall *time.Time, up *time.Duration) *Service {
	t.Helper()
	s := NewService(cfg)
	s.wall = func() time.Time { return *wall }
	s.up = func() time.Duration { return *up }
	return s
}

func TestSessionOutlivesSettingTheClock(t *testing.T) {
	cfg, err := config.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wall, up := time.Date(2008, 1, 1, 0, 1, 0, 0, time.UTC), time.Minute
	s := at(t, cfg, &wall, &up)
	tok := s.IssueToken(week)
	if !s.ValidateToken(tok) {
		t.Fatal("a new session is refused")
	}
	wall, up = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), up+time.Second
	if !s.ValidateToken(tok) {
		t.Error("signed out because the network set the clock")
	}
	up += week - 2*time.Second
	if !s.ValidateToken(tok) {
		t.Error("ended before its week was over")
	}
	up += 2 * time.Second
	if s.ValidateToken(tok) {
		t.Error("still valid after a week")
	}
	// Setting the clock back must not make a session last longer.
	wall = time.Date(2008, 1, 1, 0, 0, 0, 0, time.UTC)
	if s.ValidateToken(tok) {
		t.Error("the clock was set back and an old session is valid again")
	}
}

func TestSessionAfterARestart(t *testing.T) {
	cfg, err := config.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wall, up := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), time.Hour
	tok := at(t, cfg, &wall, &up).IssueToken(week)
	up = 0
	next := at(t, cfg, &wall, &up)
	wall = wall.Add(6 * 24 * time.Hour)
	if !next.ValidateToken(tok) {
		t.Error("signed out by a restart")
	}
	wall = wall.Add(24 * time.Hour)
	if next.ValidateToken(tok) {
		t.Error("still valid after a week")
	}
	if next.ValidateToken(tok[:len(tok)-2]+"xx") || next.ValidateToken("YWRtaW46OTk5OTk5OTk5OQ.x") || next.ValidateToken("") {
		t.Error("a forged session is accepted")
	}
	// as made up to version 1.1.0
	old := fmt.Sprintf("admin:%d", wall.Add(time.Hour).Unix())
	if !next.ValidateToken(base64.RawURLEncoding.EncodeToString([]byte(old)) + "." + next.sign(old, cfg.Get().Security.SessionSecret)) {
		t.Error("the update signs everybody out")
	}
}
