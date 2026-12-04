package shortlinks_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/LouisParkin/perch-demo-api/internal/shortlinks"
)

const clientA = "203.0.113.7:5000"

// fakeClock is a clock tests move forward by hand. It is not safe for
// concurrent use.
type fakeClock struct{ now time.Time }

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func newLimitedHandler(t *testing.T) (http.Handler, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	return shortlinks.NewHandler(shortlinks.WithClock(clock.Now)), clock
}

// doFrom sends a request with no body from the Client at remoteAddr.
func doFrom(t *testing.T, h http.Handler, remoteAddr, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// followTimes follows code n times from the Client and fails unless every
// request returns want.
func followTimes(t *testing.T, h http.Handler, remoteAddr, method, code string, n, want int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		if rec := doFrom(t, h, remoteAddr, method, "/"+code); rec.Code != want {
			t.Fatalf("%s request %d = %d, want %d", method, i, rec.Code, want)
		}
	}
}

// assertRefused checks the Rate limit refusal contract and returns Retry-After.
func assertRefused(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429; body %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := decode(t, rec)["error"]; got == nil || got == "" {
		t.Errorf("want a JSON error message, got body %q", rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "" {
		t.Errorf("refused response has Location %q, want none", got)
	}
	raw := rec.Header().Get("Retry-After")
	secs, err := strconv.Atoi(raw)
	if err != nil || secs < 1 {
		t.Fatalf("Retry-After = %q, want a positive whole number of seconds", raw)
	}
	return secs
}

func visitsOf(t *testing.T, h http.Handler, code string) any {
	t.Helper()
	return decode(t, doFrom(t, h, clientA, http.MethodGet, "/links/"+code))["visits"]
}

func TestAClientCanFollowCodesSixtyTimesPerWindow(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, `{"target":"https://example.com"}`)

	for i := 1; i <= 60; i++ {
		rec := doFrom(t, h, clientA, http.MethodGet, "/"+code)
		if rec.Code != http.StatusFound {
			t.Fatalf("request %d = %d, want 302", i, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Errorf("allowed request %d has Retry-After %q, want none", i, got)
		}
	}

	if secs := assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code)); secs != 60 {
		t.Errorf("Retry-After of the 61st request at the Window start = %d, want 60", secs)
	}
}

func TestRetryAfterIsTheWholeSecondsLeftInTheWindowRoundedUp(t *testing.T) {
	for _, tc := range []struct {
		refusedAt time.Duration
		want      int
	}{
		{0, 60},
		{20500 * time.Millisecond, 40},
		{59200 * time.Millisecond, 1},
		{59999 * time.Millisecond, 1},
	} {
		t.Run(tc.refusedAt.String(), func(t *testing.T) {
			h, clock := newLimitedHandler(t)
			code := createLink(t, h, `{"target":"https://example.com"}`)
			followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)

			clock.Advance(tc.refusedAt)
			if secs := assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code)); secs != tc.want {
				t.Errorf("Retry-After = %d, want %d", secs, tc.want)
			}
		})
	}
}

func TestAFreshWindowStartsAfterRetryAfter(t *testing.T) {
	h, clock := newLimitedHandler(t)
	code := createLink(t, h, `{"target":"https://example.com"}`)

	// Start the Window half way through a wall-clock minute.
	clock.Advance(30 * time.Second)
	followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)

	// The wall-clock minute ends here, but the Client's Window does not.
	clock.Advance(30 * time.Second)
	secs := assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code))
	if secs != 30 {
		t.Errorf("Retry-After at the wall-clock minute = %d, want 30", secs)
	}

	clock.Advance(time.Duration(secs) * time.Second)
	followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)
	assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code))
}

func TestRefusedRequestsAreNotVisits(t *testing.T) {
	h, clock := newLimitedHandler(t)
	code := createLink(t, h, `{"target":"https://example.com"}`)

	followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)
	var secs int
	for range 5 {
		secs = assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code))
	}
	if visits := visitsOf(t, h, code); visits != float64(60) {
		t.Fatalf("visits after 60 allowed and 5 refused = %v, want 60", visits)
	}

	clock.Advance(time.Duration(secs) * time.Second)
	followTimes(t, h, clientA, http.MethodGet, code, 1, http.StatusFound)
	if visits := visitsOf(t, h, code); visits != float64(61) {
		t.Errorf("visits after the Window reset = %v, want 61", visits)
	}
}

func TestUnknownCodesCountAgainstTheRateLimitAndAreRefusedOverTheLimit(t *testing.T) {
	h, _ := newLimitedHandler(t)

	for i := 1; i <= 60; i++ {
		rec := doFrom(t, h, clientA, http.MethodGet, "/nope123")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("request %d = %d, want 404", i, rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Errorf("404 response %d has Retry-After %q, want none", i, got)
		}
	}

	assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/nope123"))
}

func TestHeadRequestsCountAgainstTheRateLimitButAreNotVisits(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, `{"target":"https://example.com"}`)

	followTimes(t, h, clientA, http.MethodHead, code, 30, http.StatusFound)
	followTimes(t, h, clientA, http.MethodGet, code, 30, http.StatusFound)

	assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code))
	assertRefused(t, doFrom(t, h, clientA, http.MethodHead, "/"+code))

	if visits := visitsOf(t, h, code); visits != float64(30) {
		t.Errorf("visits after 30 HEAD, 30 GET and refused requests = %v, want 30", visits)
	}
}
