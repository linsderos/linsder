package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// A new station must have its own password, no position and nothing open to the internet.
func TestNewStation(t *testing.T) {
	t.Setenv("LINSDER_INITIAL_PASSWORD", "")
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		dir := t.TempDir()
		m, err := NewManager(dir)
		if err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(dir, "config", "first-password")
		raw, err := os.ReadFile(f)
		pass := strings.TrimSpace(string(raw))
		if err != nil || !regexp.MustCompile(`^[a-z2-9]{4}-[a-z2-9]{4}-[a-z2-9]{4}$`).MatchString(pass) || seen[pass] {
			t.Fatalf("first password %q %v", pass, err)
		}
		seen[pass] = true
		c := m.Get()
		if bcrypt.CompareHashAndPassword([]byte(c.Security.PasswordHash), []byte(pass)) != nil || m.UsingDefaultPassword() || !m.FirstPassword() {
			t.Error("the shown password does not open the station")
		}
		if c.Station.Located() || c.Station.Callsign != "" || c.Security.PublicShowcase || c.Tunnel.Mode != "disabled" || c.Wifi.SSID != "" {
			t.Errorf("defaults are not neutral: %+v", c)
		}
		if info, _ := os.Stat(f); info.Mode().Perm() != 0o600 {
			t.Error("others can read the first password")
		}
		if again, err := NewManager(dir); err != nil || again.Get().Security.PasswordHash != c.Security.PasswordHash {
			t.Error("a restart changed the password")
		}
		if err := m.SetPassword("my own words"); err != nil || m.FirstPassword() {
			t.Error("the first password is still on file after a change")
		}
	}
}

// ADMIN_PASSWORD in linsder.conf is handed over at every start, but must not undo a later change.
func TestPasswordFromSettingsFile(t *testing.T) {
	dir := t.TempDir()
	start := func(pass string) *Manager {
		if err := os.WriteFile(filepath.Join(dir, "linsder-admin.pass"), []byte(pass+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := NewManager(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Update(func(*Config) {}); err != nil {
			t.Fatal(err)
		}
		return m
	}
	is := func(m *Manager, pass string) bool {
		return bcrypt.CompareHashAndPassword([]byte(m.Get().Security.PasswordHash), []byte(pass)) == nil
	}
	m := start("from the file")
	if !is(m, "from the file") || m.FirstPassword() {
		t.Fatal("the password from the file does not work")
	}
	if err := m.SetPassword("changed in the page"); err != nil {
		t.Fatal(err)
	}
	if m = start("from the file"); !is(m, "changed in the page") {
		t.Error("a restart undid the changed password")
	}
	if m = start("a new one in the file"); !is(m, "a new one in the file") {
		t.Error("a new password in the file was ignored")
	}
	if _, err := os.Stat(filepath.Join(dir, "linsder-admin.pass")); err == nil {
		t.Error("the plain password was left on the disk")
	}
}
