package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
	"golang.org/x/crypto/bcrypt"
)

const CookieName = "linsder_session"

type attemptRecord struct {
	count   int
	resetAt time.Time
}

type Service struct {
	cfg      *config.Manager
	mu       sync.Mutex
	attempts map[string]*attemptRecord

	// Many boards have no clock of their own, and old PCs start in 2008 when their battery is
	// empty. The network then sets the time in one jump, seconds after the start. A session made
	// before that jump has to outlive it, so its age is measured by the time this program runs.
	run  string // names this run of the program
	wall func() time.Time
	up   func() time.Duration
}

func NewService(cfg *config.Manager) *Service {
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		panic(err) // without random numbers no session would be safe
	}
	started := time.Now()
	return &Service{
		cfg:      cfg,
		attempts: make(map[string]*attemptRecord),
		run:      hex.EncodeToString(id),
		wall:     time.Now,
		up:       func() time.Duration { return time.Since(started) }, // not moved by setting the clock
	}
}

// clientIP names the visitor for the sign-in limit. Forwarding headers count only when
// the tunnel program on this computer sent the request; anyone else could invent them
// and get unlimited password guesses.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if cf := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); cf != nil {
			return cf.String()
		}
	}
	return host
}

// ThroughTunnel reports whether a request came from the internet through Cloudflare.
func ThroughTunnel(r *http.Request) bool {
	return r.Header.Get("CF-Connecting-IP") != "" || r.Header.Get("CF-Ray") != ""
}

func (s *Service) CheckRateLimit(r *http.Request) bool {
	ip := clientIP(r)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.attempts) > 500 { // forget finished entries so the list cannot grow without end
		for k, v := range s.attempts {
			if now.After(v.resetAt) {
				delete(s.attempts, k)
			}
		}
	}
	rec, ok := s.attempts[ip]
	if !ok || now.After(rec.resetAt) {
		s.attempts[ip] = &attemptRecord{count: 0, resetAt: now.Add(5 * time.Minute)}
		return true
	}
	return rec.count < 10
}

func (s *Service) RecordFailure(r *http.Request) {
	ip := clientIP(r)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.attempts[ip]
	if !ok || now.After(rec.resetAt) {
		s.attempts[ip] = &attemptRecord{count: 1, resetAt: now.Add(5 * time.Minute)}
		return
	}
	rec.count++
}

func (s *Service) ClearFailures(r *http.Request) {
	ip := clientIP(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.attempts, ip)
}

func (s *Service) VerifyPassword(plain string) bool {
	c := s.cfg.Get()
	return bcrypt.CompareHashAndPassword([]byte(c.Security.PasswordHash), []byte(plain)) == nil
}

func (s *Service) IssueToken(ttl time.Duration) string {
	c := s.cfg.Get()
	payload := fmt.Sprintf("admin:%d:%s:%d", s.wall().Add(ttl).Unix(), s.run, int64((s.up() + ttl).Seconds()))
	sig := s.sign(payload, c.Security.SessionSecret)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
}

func (s *Service) ValidateToken(tok string) bool {
	if tok == "" {
		return false
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 2 {
		return false
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	payload := string(rawPayload)
	c := s.cfg.Get()
	expectedSig := s.sign(payload, c.Security.SessionSecret)
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return false
	}
	fields := strings.Split(payload, ":")
	if (len(fields) != 2 && len(fields) != 4) || fields[0] != "admin" { // two fields up to version 1.1.0
		return false
	}
	if len(fields) == 4 && fields[2] == s.run {
		until, err := strconv.ParseInt(fields[3], 10, 64)
		return err == nil && int64(s.up().Seconds()) < until
	}
	exp, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return false
	}
	return s.wall().Unix() < exp
}

func (s *Service) IsAuthenticated(r *http.Request) bool {
	if cookie, err := r.Cookie(CookieName); err == nil {
		if s.ValidateToken(cookie.Value) {
			return true
		}
	}
	authHdr := r.Header.Get("Authorization")
	if strings.HasPrefix(authHdr, "Bearer ") {
		return s.ValidateToken(strings.TrimPrefix(authHdr, "Bearer "))
	}
	return false
}

func (s *Service) SetSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int((7 * 24 * time.Hour).Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Service) sign(payload, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
