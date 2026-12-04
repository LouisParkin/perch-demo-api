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

// The Rate limit: at most rateLimit requests to follow Codes per Client per
// Window (see docs/adr/0002-per-client-fixed-window-rate-limit.md).
const (
	rateLimit       = 60
	rateLimitWindow = time.Minute

	// maxTrackedClients bounds the Clients tracked at once.
	maxTrackedClients = 10000
)

// clientWindow is one Client's current Window and how many requests it has
// counted so far.
type clientWindow struct {
	start time.Time
	count int
}

type server struct {
	mu      sync.Mutex
	links   map[string]*link
	windows map[string]clientWindow
	now     func() time.Time
}

// Option configures NewHandler.
type Option func(*server)

// WithClock sets the clock the handler reads the time from. It defaults to
// time.Now. A nil clock is ignored.
func WithClock(now func() time.Time) Option {
	return func(s *server) {
		if now != nil {
			s.now = now
		}
	}
}

// NewHandler returns the HTTP handler for the shortlinks API, backed by an
// in-memory store (see docs/adr/0001-in-memory-store.md).
func NewHandler(opts ...Option) http.Handler {
	s := &server{links: map[string]*link{}, windows: map[string]clientWindow{}, now: time.Now}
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
	if retryAfter, allowed := s.allowFollow(clientKey(r)); !allowed {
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

// clientKey identifies the Client by the IP of the direct connection. Forwarding
// headers are never read, because any Client can forge them.
func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// allowFollow counts one request to follow a Code against the Client's Window.
// If the request is over the Rate limit it returns false and the whole seconds
// left in the Window, rounded up and at least 1. Callers must hold s.mu.
func (s *server) allowFollow(client string) (retryAfter int, allowed bool) {
	now := s.now()
	w, tracked := s.windows[client]
	if !tracked && len(s.windows) >= maxTrackedClients {
		// Make room by dropping expired entries only: a live counter is never
		// evicted, or an over-limit Client could get a fresh Window.
		earliest := now.Add(rateLimitWindow)
		for c, cw := range s.windows {
			if windowEnded(cw, now) {
				delete(s.windows, c)
			} else if cw.start.Before(earliest) {
				earliest = cw.start
			}
		}
		if len(s.windows) >= maxTrackedClients {
			return retrySeconds(earliest.Add(rateLimitWindow).Sub(now)), false
		}
	}
	if !tracked || windowEnded(w, now) {
		w = clientWindow{start: now}
	}
	if w.count >= rateLimit {
		return retrySeconds(w.start.Add(rateLimitWindow).Sub(now)), false
	}
	w.count++
	s.windows[client] = w
	return 0, true
}

// windowEnded reports whether the Client's Window is over at now.
func windowEnded(cw clientWindow, now time.Time) bool {
	return !now.Before(cw.start.Add(rateLimitWindow))
}

// retrySeconds rounds a wait up to whole seconds, at least 1.
func retrySeconds(left time.Duration) int {
	return max(int((left+time.Second-1)/time.Second), 1)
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
