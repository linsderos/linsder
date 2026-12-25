package tunnel

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
	"github.com/nanobiolog/linsder-os/server/internal/radio"
)

var (
	quickURL   = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)
	logHost    = regexp.MustCompile(`\\?"hostname\\?":\s*\\?"([A-Za-z0-9.-]{3,253})\\?"`)
	tokenShape = regexp.MustCompile(`[A-Za-z0-9+/_-]{60,}={0,2}`)
)

// CleanToken accepts a bare token or the whole install command that Cloudflare shows,
// and checks that it really is a tunnel token.
func CleanToken(in string) (string, error) {
	for _, tok := range tokenShape.FindAllString(in, 4) {
		raw, err := base64.StdEncoding.DecodeString(tok)
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(tok, "="))
		}
		if err != nil {
			continue
		}
		var v struct{ A, T, S string }
		if json.Unmarshal(raw, &v) == nil && v.A != "" && v.T != "" && v.S != "" {
			return tok, nil
		}
	}
	return "", errors.New("this is not a Cloudflare tunnel token")
}

// hostFromLog reads the public address out of cloudflared's configuration line.
func hostFromLog(line string) string {
	if m := logHost.FindStringSubmatch(line); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

type Status struct {
	Mode      string     `json:"mode"`
	URL       string     `json:"url"`
	Running   bool       `json:"running"`   // the program runs
	Connected bool       `json:"connected"` // Cloudflare accepted the connection
	Permanent bool       `json:"permanent"` // the address stays the same after a restart
	Since     *time.Time `json:"since,omitempty"`
	Error     string     `json:"error,omitempty"`
}

type Manager struct {
	cfg  *config.Manager
	log  *radio.LogRing
	addr string // local address cloudflared should forward to

	mu     sync.Mutex
	status Status
	cancel context.CancelFunc
	wake   chan struct{}
}

func New(cfg *config.Manager, log *radio.LogRing, localPort string) *Manager {
	return &Manager{cfg: cfg, log: log, addr: "http://127.0.0.1:" + localPort, wake: make(chan struct{}, 1)}
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

func (m *Manager) set(fn func(*Status)) {
	m.mu.Lock()
	fn(&m.status)
	m.mu.Unlock()
}

// Restart stops the current tunnel; the loop starts a new one from the saved config.
func (m *Manager) Restart() {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func online() bool {
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Head("https://1.1.1.1")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// Run keeps a Cloudflare tunnel alive according to the config until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		c := m.cfg.Get().Tunnel
		m.set(func(s *Status) { s.Mode, s.Connected, s.Permanent, s.Since = c.Mode, false, c.Mode == "token", nil })
		if c.Mode == "disabled" || c.Mode == "" {
			m.set(func(s *Status) { s.Running = false; s.URL = ""; s.Error = "" })
			if !m.wait(ctx, time.Hour) {
				return
			}
			continue
		}
		if _, err := exec.LookPath("cloudflared"); err != nil {
			m.set(func(s *Status) { s.Running = false; s.Error = "cloudflared is not installed" })
			if !m.wait(ctx, 5*time.Minute) {
				return
			}
			continue
		}
		if !online() {
			m.set(func(s *Status) { s.Running = false; s.Error = "Waiting for internet" })
			if !m.wait(ctx, 30*time.Second) {
				return
			}
			continue
		}

		runCtx, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		m.cancel = cancel
		m.mu.Unlock()

		var cmd *exec.Cmd
		if c.Mode == "token" {
			tok, err := CleanToken(c.Token)
			if err != nil {
				// Never fall back to a random address: that would silently change the link.
				cancel()
				m.set(func(s *Status) {
					s.Running, s.URL, s.Error = false, address(c.CustomDomain), "The permanent address needs a valid tunnel token"
				})
				if !m.wait(ctx, time.Hour) {
					return
				}
				continue
			}
			// The token goes through the environment, not the command line, where any
			// program on this computer could read it.
			cmd = radio.Command(runCtx, "cloudflared", "tunnel", "--no-autoupdate", "run")
			cmd.Env = append(os.Environ(), "TUNNEL_TOKEN="+tok)
			m.set(func(s *Status) { s.URL = address(c.CustomDomain); s.Error = "" })
		} else {
			cmd = radio.Command(runCtx, "cloudflared", "tunnel", "--no-autoupdate", "--url", m.addr)
			m.set(func(s *Status) { s.URL = ""; s.Error = "" })
		}
		stderr, _ := cmd.StderrPipe()
		started := time.Now()
		if err := cmd.Start(); err != nil {
			cancel()
			m.set(func(s *Status) { s.Running = false; s.Error = err.Error() })
			if !m.wait(ctx, backoff) {
				return
			}
			continue
		}
		m.set(func(s *Status) { s.Running = true })
		go func() {
			sc := bufio.NewScanner(stderr)
			sc.Buffer(make([]byte, 0, 64*1024), 256*1024)
			for sc.Scan() {
				line := sc.Text()
				if strings.Contains(line, "Registered tunnel connection") {
					now := time.Now().UTC()
					m.set(func(s *Status) {
						if !s.Connected {
							s.Connected, s.Since, s.Error = true, &now, ""
						}
					})
				}
				if strings.Contains(line, " ERR ") && !strings.Contains(line, "eyJ") {
					m.log.Add("tunnel: " + line)
				}
				if c.Mode == "token" {
					if h := hostFromLog(line); h != "" {
						m.set(func(s *Status) { s.URL = "https://" + h })
					}
				} else {
					if u := quickURL.FindString(line); u != "" {
						m.set(func(s *Status) { s.URL = u })
						m.log.Add("tunnel: " + u)
					}
				}
			}
		}()
		err := cmd.Wait()
		cancel()
		if ctx.Err() != nil {
			return
		}
		msg := "cloudflared stopped"
		if err != nil {
			msg = "cloudflared: " + err.Error()
		}
		m.set(func(s *Status) {
			s.Running, s.Connected, s.Since, s.Error = false, false, nil, msg
			if c.Mode != "token" {
				s.URL = ""
			}
		})
		if time.Since(started) > 2*time.Minute {
			backoff = 5 * time.Second
		}
		if !m.wait(ctx, backoff) {
			return
		}
		if backoff < 2*time.Minute {
			backoff *= 2
		}
	}
}

func address(domain string) string {
	domain = strings.TrimSpace(domain)
	if domain == "" || strings.HasPrefix(domain, "https://") {
		return domain
	}
	return "https://" + strings.TrimPrefix(domain, "http://")
}

func (m *Manager) wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	case <-m.wake:
	}
	return true
}
