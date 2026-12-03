// Package shortlinks serves the shortlinks HTTP API.
package shortlinks

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"
)

const maxBodyBytes = 16 << 10

type link struct {
	Code   string `json:"code"`
	Target string `json:"target"`
	Visits int    `json:"visits"`
}

const (
	rateLimit       = 60
	rateLimitWindow = time.Minute
	maxClients      = 10000
)

// clientWindow is one Client's fixed Rate Limit window.
type clientWindow struct {
	start time.Time
	count int
}

type server struct {
	mu      sync.Mutex
	links   map[string]*link
	clients map[string]*clientWindow
	now     func() time.Time
}

// clientOf returns the Client of a request: the host of its direct remote
// address, or the whole address if it has no port. Forwarding headers are ignored.
func clientOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// allow reports whether the Client may make another request under the Rate
// Limit, and records the request if so. If not, it also returns the whole
// seconds left in the Client's window, rounded up, at least 1.
// Callers must hold s.mu.
func (s *server) allow(client string, now time.Time) (bool, int) {
	w, ok := s.clients[client]
	if !ok && len(s.clients) >= maxClients {
		earliestEnd := now.Add(rateLimitWindow)
		for c, cw := range s.clients {
			end := cw.start.Add(rateLimitWindow)
			if !now.Before(end) {
				delete(s.clients, c)
			} else if end.Before(earliestEnd) {
				earliestEnd = end
			}
		}
		if len(s.clients) >= maxClients {
			return false, secondsUntil(earliestEnd, now)
		}
	}
	if !ok || !now.Before(w.start.Add(rateLimitWindow)) {
		s.clients[client] = &clientWindow{start: now, count: 1}
		return true, 0
	}
	if w.count < rateLimit {
		w.count++
		return true, 0
	}
	return false, secondsUntil(w.start.Add(rateLimitWindow), now)
}

// secondsUntil returns the whole seconds from now to end, rounded up, at least 1.
func secondsUntil(end, now time.Time) int {
	left := end.Sub(now)
	return max(int((left+time.Second-1)/time.Second), 1)
}

// Option configures NewHandler.
type Option func(*server)

// WithClock supplies the clock used by the Rate Limit. It defaults to time.Now.
func WithClock(now func() time.Time) Option {
	return func(s *server) { s.now = now }
}

// NewHandler returns the HTTP handler for the shortlinks API, backed by an
// in-memory store (see docs/adr/0001-in-memory-store.md).
func NewHandler(opts ...Option) http.Handler {
	s := &server{links: map[string]*link{}, clients: map[string]*clientWindow{}, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /links", s.createLink)
	mux.HandleFunc("GET /links/{code}", s.linkDetails)
	mux.HandleFunc("GET /{code}", s.visit)
	return jsonRoutingErrors(mux)
}

// jsonRoutingErrors replaces the mux's plain-text 404 and 405 responses with
// JSON errors, keeping headers such as Allow.
func jsonRoutingErrors(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		discard := &statusOnly{ResponseWriter: w, status: http.StatusNotFound}
		mux.ServeHTTP(discard, r)
		if discard.status == http.StatusMethodNotAllowed {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeError(w, http.StatusNotFound, "not found")
	})
}

// statusOnly records the status a handler sets and drops its body.
type statusOnly struct {
	http.ResponseWriter
	status int
}

func (s *statusOnly) WriteHeader(status int)      { s.status = status }
func (s *statusOnly) Write(b []byte) (int, error) { return len(b), nil }

func (s *server) createLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Target string `json:"target"`
		Code   string `json:"code"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	if err == nil {
		switch extra := dec.Decode(&struct{}{}); {
		case extra == nil:
			err = errors.New("trailing data")
		case extra != io.EOF:
			err = extra
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body is too large")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "request body must be one JSON object with only target and code")
		return
	}
	if !validTarget(req.Target) {
		writeError(w, http.StatusBadRequest, "target must be an absolute http or https URL")
		return
	}
	if req.Code != "" && !validCustomCode(req.Code) {
		writeError(w, http.StatusBadRequest, "code must be 3-32 letters, digits, '-' or '_', and not a reserved word")
		return
	}

	s.mu.Lock()
	code := req.Code
	if code == "" {
		generated, err := s.newCode()
		if err != nil {
			s.mu.Unlock()
			writeError(w, http.StatusInternalServerError, "could not generate a code")
			return
		}
		code = generated
	} else if _, taken := s.links[code]; taken {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "code is already in use")
		return
	}
	l := &link{Code: code, Target: req.Target}
	s.links[code] = l
	created := *l
	s.mu.Unlock()

	w.Header().Set("Location", "/links/"+created.Code)
	writeJSON(w, http.StatusCreated, created)
}

func (s *server) visit(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if ok, retryAfter := s.allow(clientOf(r), s.now()); !ok {
		s.mu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeError(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	l, ok := s.links[r.PathValue("code")]
	var target string
	if ok {
		target = l.Target
		// HEAD requests come from link checkers and previews, not people following the Link.
		if r.Method != http.MethodHead {
			l.Visits++
		}
	}
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "no link with that code")
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *server) linkDetails(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	l, ok := s.links[r.PathValue("code")]
	var snapshot link
	if ok {
		snapshot = *l
	}
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "no link with that code")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func validTarget(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

var customCodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)

// reservedCodes would be shadowed by the API's own routes.
var reservedCodes = map[string]bool{"health": true, "links": true}

func validCustomCode(code string) bool {
	return customCodePattern.MatchString(code) && !reservedCodes[code]
}

// codeAlphabet leaves out characters that are easy to confuse: 0/O/o, 1/l/I.
const codeAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

const codeLength = 7

// newCode returns an unused generated Code. Callers must hold s.mu.
func (s *server) newCode() (string, error) {
	// Bytes at or above this bound are rejected so every character is equally likely.
	bound := byte(256 - 256%len(codeAlphabet))
	buf := make([]byte, 32)
	for {
		code := make([]byte, 0, codeLength)
		for len(code) < codeLength {
			if _, err := rand.Read(buf); err != nil {
				return "", err
			}
			for _, b := range buf {
				if b < bound && len(code) < codeLength {
					code = append(code, codeAlphabet[int(b)%len(codeAlphabet)])
				}
			}
		}
		if _, taken := s.links[string(code)]; !taken {
			return string(code), nil
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
