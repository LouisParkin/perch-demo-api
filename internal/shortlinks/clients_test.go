package shortlinks_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	clientB = "198.51.100.9:6000"
	body    = `{"target":"https://example.com"}`
)

func TestClientsHaveIndependentRateLimits(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, body)

	followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)
	assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code))

	followTimes(t, h, clientB, http.MethodGet, code, 60, http.StatusFound)
	assertRefused(t, doFrom(t, h, clientB, http.MethodGet, "/"+code))
	assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code))
}

func TestClientsHaveIndependentWindows(t *testing.T) {
	h, clock := newLimitedHandler(t)
	code := createLink(t, h, body)

	followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)
	clock.Advance(30 * time.Second)
	followTimes(t, h, clientB, http.MethodGet, code, 60, http.StatusFound)

	clock.Advance(30 * time.Second) // A's Window has ended, B's has 30s left.
	followTimes(t, h, clientA, http.MethodGet, code, 1, http.StatusFound)
	if secs := assertRefused(t, doFrom(t, h, clientB, http.MethodGet, "/"+code)); secs != 30 {
		t.Errorf("B Retry-After = %d, want 30", secs)
	}

	clock.Advance(30 * time.Second)
	followTimes(t, h, clientB, http.MethodGet, code, 1, http.StatusFound)
}

func TestIPv6AddressesInTheSamePrefixAreSeparateClients(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, body)
	a, b := "[2001:db8::1]:5000", "[2001:db8::2]:5000"

	followTimes(t, h, a, http.MethodGet, code, 60, http.StatusFound)
	assertRefused(t, doFrom(t, h, a, http.MethodGet, "/"+code))
	followTimes(t, h, b, http.MethodGet, code, 60, http.StatusFound)
	assertRefused(t, doFrom(t, h, b, http.MethodGet, "/"+code))
}

func TestTheSameIPOnDifferentPortsSharesOneRateLimit(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, body)

	followTimes(t, h, "203.0.113.7:1000", http.MethodGet, code, 30, http.StatusFound)
	followTimes(t, h, "203.0.113.7:2000", http.MethodGet, code, 30, http.StatusFound)
	assertRefused(t, doFrom(t, h, "203.0.113.7:3000", http.MethodGet, "/"+code))
}

func TestForwardingHeadersAreIgnored(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, body)
	followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)

	for name, value := range map[string]string{
		"X-Forwarded-For": "192.0.2.50",
		"X-Real-IP":       "192.0.2.51",
		"Forwarded":       "for=192.0.2.52",
	} {
		req := httptest.NewRequest(http.MethodGet, "/"+code, nil)
		req.RemoteAddr = clientA
		req.Header.Set(name, value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assertRefused(t, rec)
	}
}

func TestOtherRoutesStayAvailableToAClientOverTheLimit(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, body)
	followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)
	assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code))

	req := httptest.NewRequest(http.MethodPost, "/links", strings.NewReader(body))
	req.RemoteAddr = clientA
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Errorf("POST /links = %d, want 201", rec.Code)
	}
	if rec := doFrom(t, h, clientA, http.MethodGet, "/links/"+code); rec.Code != http.StatusOK {
		t.Errorf("GET /links/{code} = %d, want 200", rec.Code)
	}
	if rec := doFrom(t, h, clientA, http.MethodGet, "/health"); rec.Code != http.StatusOK {
		t.Errorf("GET /health = %d, want 200", rec.Code)
	}
}

func TestOtherRoutesDoNotUseUpTheRateLimitForFollowingCodes(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, body)

	for range 100 {
		doFrom(t, h, clientA, http.MethodGet, "/health")
		doFrom(t, h, clientA, http.MethodGet, "/links/"+code)
		req := httptest.NewRequest(http.MethodPost, "/links", strings.NewReader(body))
		req.RemoteAddr = clientA
		h.ServeHTTP(httptest.NewRecorder(), req)
		// Routing errors: unknown path with extra segments, and wrong method.
		if rec := doFrom(t, h, clientA, http.MethodGet, "/a/b/c"); rec.Code != http.StatusNotFound {
			t.Fatalf("GET /a/b/c = %d, want 404", rec.Code)
		}
		if rec := doFrom(t, h, clientA, http.MethodDelete, "/"+code); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("DELETE /{code} = %d, want 405", rec.Code)
		}
	}

	followTimes(t, h, clientA, http.MethodGet, code, 60, http.StatusFound)
	assertRefused(t, doFrom(t, h, clientA, http.MethodGet, "/"+code))
}
