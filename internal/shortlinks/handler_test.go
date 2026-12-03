package shortlinks_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LouisParkin/perch-demo-api/internal/shortlinks"
)

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("response is not a JSON object: %v; body %q", err, rec.Body.String())
	}
	return v
}

func TestHealthReportsOK(t *testing.T) {
	rec := do(t, shortlinks.NewHandler(), http.MethodGet, "/health", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := decode(t, rec)["status"]; got != "ok" {
		t.Errorf("status field = %v, want ok", got)
	}
}

func TestCreatedLinkRedirectsToItsTarget(t *testing.T) {
	h := shortlinks.NewHandler()

	rec := do(t, h, http.MethodPost, "/links", `{"target":"https://example.com/docs?page=2"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201; body %q", rec.Code, rec.Body.String())
	}
	link := decode(t, rec)
	code, _ := link["code"].(string)
	if code == "" {
		t.Fatalf("created link has no code: %v", link)
	}
	if link["target"] != "https://example.com/docs?page=2" {
		t.Errorf("target = %v, want the submitted URL", link["target"])
	}
	if got := rec.Header().Get("Location"); got != "/links/"+code {
		t.Errorf("Location = %q, want /links/%s", got, code)
	}

	rec = do(t, h, http.MethodGet, "/"+code, "")
	if rec.Code != http.StatusFound {
		t.Fatalf("visit status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "https://example.com/docs?page=2" {
		t.Errorf("redirect Location = %q, want the target", got)
	}
}

func TestVisitingAnUnknownCodeIsNotFound(t *testing.T) {
	rec := do(t, shortlinks.NewHandler(), http.MethodGet, "/nope123", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if got := decode(t, rec)["error"]; got == nil || got == "" {
		t.Errorf("want a JSON error message, got body %q", rec.Body.String())
	}
}

func TestCreatingALinkRejectsAnInvalidTarget(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":        `target=https://example.com`,
		"missing target":  `{}`,
		"relative URL":    `{"target":"/docs"}`,
		"no host":         `{"target":"https://"}`,
		"non-HTTP scheme": `{"target":"javascript:alert(1)"}`,
		"FTP scheme":      `{"target":"ftp://example.com/file"}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(t, shortlinks.NewHandler(), http.MethodPost, "/links", body)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body %q", rec.Code, rec.Body.String())
			}
			if got := decode(t, rec)["error"]; got == nil || got == "" {
				t.Errorf("want a JSON error message, got body %q", rec.Body.String())
			}
		})
	}
}

func createLink(t *testing.T, h http.Handler, body string) string {
	t.Helper()
	rec := do(t, h, http.MethodPost, "/links", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201; body %q", rec.Code, rec.Body.String())
	}
	code, ok := decode(t, rec)["code"].(string)
	if !ok || code == "" {
		t.Fatalf("created link has no code; body %q", rec.Body.String())
	}
	return code
}

func TestLinkDetailsCountVisits(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	rec := do(t, h, http.MethodGet, "/links/"+code, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("details status = %d, want 200", rec.Code)
	}
	got := decode(t, rec)
	if got["code"] != code || got["target"] != "https://example.com" || got["visits"] != float64(0) {
		t.Errorf("new link details = %v, want code %s, target https://example.com, 0 visits", got, code)
	}

	do(t, h, http.MethodGet, "/"+code, "")
	do(t, h, http.MethodGet, "/"+code, "")

	if visits := decode(t, do(t, h, http.MethodGet, "/links/"+code, ""))["visits"]; visits != float64(2) {
		t.Errorf("visits after two redirects = %v, want 2", visits)
	}
}

func TestDetailsOfAnUnknownCodeAreNotFound(t *testing.T) {
	rec := do(t, shortlinks.NewHandler(), http.MethodGet, "/links/nope123", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestALinkCanHaveACustomCode(t *testing.T) {
	h := shortlinks.NewHandler()

	if code := createLink(t, h, `{"target":"https://example.com","code":"team-docs"}`); code != "team-docs" {
		t.Fatalf("code = %q, want team-docs", code)
	}
	if got := do(t, h, http.MethodGet, "/team-docs", "").Header().Get("Location"); got != "https://example.com" {
		t.Errorf("redirect Location = %q, want https://example.com", got)
	}
}

func TestACustomCodeAlreadyInUseIsAConflict(t *testing.T) {
	h := shortlinks.NewHandler()
	createLink(t, h, `{"target":"https://example.com","code":"team-docs"}`)

	rec := do(t, h, http.MethodPost, "/links", `{"target":"https://example.org","code":"team-docs"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if got := do(t, h, http.MethodGet, "/team-docs", "").Header().Get("Location"); got != "https://example.com" {
		t.Errorf("redirect Location = %q, want the original target", got)
	}
}

func TestAnInvalidCustomCodeIsRejected(t *testing.T) {
	for name, code := range map[string]string{
		"too short":       "ab",
		"too long":        strings.Repeat("a", 33),
		"has a slash":     "a/b",
		"has a space":     "a b",
		"reserved health": "health",
		"reserved links":  "links",
	} {
		t.Run(name, func(t *testing.T) {
			body, _ := json.Marshal(map[string]string{"target": "https://example.com", "code": code})
			rec := do(t, shortlinks.NewHandler(), http.MethodPost, "/links", string(body))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestConcurrentVisitsAreAllCounted(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			do(t, h, http.MethodGet, "/"+code, "")
			do(t, h, http.MethodGet, "/links/"+code, "")
		}()
	}
	wg.Wait()

	if visits := decode(t, do(t, h, http.MethodGet, "/links/"+code, ""))["visits"]; visits != float64(50) {
		t.Errorf("visits = %v, want 50", visits)
	}
}

func TestRoutingErrorsAreJSON(t *testing.T) {
	h := shortlinks.NewHandler()

	for name, tc := range map[string]struct {
		method, path string
		status       int
	}{
		"unknown path":       {http.MethodGet, "/links/", http.StatusNotFound},
		"unsupported method": {http.MethodDelete, "/links", http.StatusMethodNotAllowed},
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(t, h, tc.method, tc.path, "")

			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if got := decode(t, rec)["error"]; got == nil || got == "" {
				t.Errorf("want a JSON error message, got body %q", rec.Body.String())
			}
		})
	}

	if allow := do(t, h, http.MethodDelete, "/links", "").Header().Get("Allow"); !strings.Contains(allow, "POST") {
		t.Errorf("Allow = %q, want it to include POST", allow)
	}
}

func TestCreatingALinkRejectsAMalformedBody(t *testing.T) {
	for name, body := range map[string]string{
		"trailing data": `{"target":"https://example.com"}garbage`,
		"unknown field": `{"target":"https://example.com","tags":["x"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(t, shortlinks.NewHandler(), http.MethodPost, "/links", body)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestCreatingALinkRejectsAnOversizedBody(t *testing.T) {
	for name, body := range map[string]string{
		"oversized object":                       `{"target":"https://example.com/` + strings.Repeat("a", 64<<10) + `"}`,
		"valid object then oversized whitespace": `{"target":"https://example.com"}` + strings.Repeat(" ", 64<<10),
	} {
		t.Run(name, func(t *testing.T) {
			rec := do(t, shortlinks.NewHandler(), http.MethodPost, "/links", body)

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413", rec.Code)
			}
			if got := decode(t, rec)["error"]; got == nil || got == "" {
				t.Errorf("want a JSON error message, got body %q", rec.Body.String())
			}
		})
	}
}

func TestAHeadRequestIsNotAVisit(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	rec := do(t, h, http.MethodHead, "/"+code, "")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://example.com" {
		t.Fatalf("HEAD = %d to %q, want 302 to https://example.com", rec.Code, rec.Header().Get("Location"))
	}

	if visits := decode(t, do(t, h, http.MethodGet, "/links/"+code, ""))["visits"]; visits != float64(0) {
		t.Errorf("visits after a HEAD request = %v, want 0", visits)
	}
}

func doFrom(t *testing.T, h http.Handler, remoteAddr, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func visitsOf(t *testing.T, h http.Handler, code string) float64 {
	t.Helper()
	v, _ := decode(t, do(t, h, http.MethodGet, "/links/"+code, ""))["visits"].(float64)
	return v
}

// useUpBudget makes 60 allowed GETs from addr and checks the 61st is refused.
func useUpBudget(t *testing.T, h http.Handler, addr, code string) {
	t.Helper()
	for i := 1; i <= 60; i++ {
		rec := doFrom(t, h, addr, http.MethodGet, "/"+code)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://example.com" {
			t.Fatalf("%s request %d = %d to %q, want 302 to the Target", addr, i, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := doFrom(t, h, addr, http.MethodGet, "/"+code); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("%s request 61 = %d, want 429", addr, rec.Code)
	}
}

func TestEachClientHasItsOwnRateLimit(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	useUpBudget(t, h, "192.0.2.1:1234", code)
	useUpBudget(t, h, "198.51.100.7:1234", code)

	if rec := doFrom(t, h, "192.0.2.1:1234", http.MethodGet, "/"+code); rec.Code != http.StatusTooManyRequests {
		t.Errorf("Client A after B went over = %d, want 429", rec.Code)
	}
}

func TestTheSameIPOnDifferentPortsSharesOneRateLimit(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	for i := range 60 {
		doFrom(t, h, "192.0.2.1:"+strconv.Itoa(1000+i), http.MethodGet, "/"+code)
	}
	if rec := doFrom(t, h, "192.0.2.1:9999", http.MethodGet, "/"+code); rec.Code != http.StatusTooManyRequests {
		t.Errorf("status on a new port = %d, want 429", rec.Code)
	}
}

func TestForwardingHeadersDoNotChangeTheClient(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	send := func(i int) int {
		req := httptest.NewRequest(http.MethodGet, "/"+code, nil)
		req.RemoteAddr = "192.0.2.1:1234"
		req.Header.Set("X-Forwarded-For", "203.0.113."+strconv.Itoa(i%250))
		req.Header.Set("X-Real-IP", "203.0.113."+strconv.Itoa(i%250))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for i := range 60 {
		if got := send(i); got != http.StatusFound {
			t.Fatalf("request %d = %d, want 302", i+1, got)
		}
	}
	if got := send(61); got != http.StatusTooManyRequests {
		t.Errorf("request 61 with a new forwarding header = %d, want 429", got)
	}
}

func TestAnIPv6ClientIsSeparateFromIPv4(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	useUpBudget(t, h, "192.0.2.1:1234", code)
	useUpBudget(t, h, "[2001:db8::1]:1234", code)
}

func TestARefusedRequestIsAJSONError(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)
	useUpBudget(t, h, "192.0.2.1:1234", code)

	rec := doFrom(t, h, "192.0.2.1:1234", http.MethodGet, "/"+code)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := rec.Header().Get("Location"); got != "" {
		t.Errorf("Location = %q, want none", got)
	}
	if got := decode(t, rec)["error"]; got != "too many requests" {
		t.Errorf("error = %v, want \"too many requests\"", got)
	}
}

func TestRefusedRequestsAreNotVisits(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	useUpBudget(t, h, "192.0.2.1:1234", code)
	for range 9 {
		if rec := doFrom(t, h, "192.0.2.1:1234", http.MethodGet, "/"+code); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", rec.Code)
		} else if loc := rec.Header().Get("Location"); loc != "" {
			t.Fatalf("refused request has Location %q, want none", loc)
		}
	}
	if v := visitsOf(t, h, code); v != 60 {
		t.Errorf("visits after one Client went over = %v, want 60", v)
	}

	useUpBudget(t, h, "198.51.100.7:1234", code)
	if v := visitsOf(t, h, code); v != 120 {
		t.Errorf("visits after two Clients went over = %v, want 120", v)
	}
}

func TestHeadAndUnknownCodesUseUpTheRateLimit(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)
	addr := "192.0.2.1:1234"

	for range 30 {
		if rec := doFrom(t, h, addr, http.MethodHead, "/"+code); rec.Code != http.StatusFound {
			t.Fatalf("HEAD = %d, want 302", rec.Code)
		}
		if rec := doFrom(t, h, addr, http.MethodGet, "/nope123"); rec.Code != http.StatusNotFound {
			t.Fatalf("unknown Code = %d, want 404", rec.Code)
		}
	}
	if rec := doFrom(t, h, addr, http.MethodGet, "/"+code); rec.Code != http.StatusTooManyRequests {
		t.Errorf("GET after 60 other requests = %d, want 429", rec.Code)
	}
	if rec := doFrom(t, h, addr, http.MethodHead, "/"+code); rec.Code != http.StatusTooManyRequests {
		t.Errorf("refused HEAD = %d, want 429", rec.Code)
	}
	if v := visitsOf(t, h, code); v != 0 {
		t.Errorf("visits = %v, want 0", v)
	}
}

func TestOtherRoutesAreNotRateLimited(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)
	addr := "192.0.2.1:1234"
	useUpBudget(t, h, addr, code)

	req := httptest.NewRequest(http.MethodPost, "/links", strings.NewReader(`{"target":"https://example.org"}`))
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Errorf("POST /links = %d, want 201", rec.Code)
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, "/links/" + code, http.StatusOK},
		{http.MethodGet, "/health", http.StatusOK},
		{http.MethodGet, "/links/", http.StatusNotFound},
		{http.MethodDelete, "/links", http.StatusMethodNotAllowed},
	} {
		if rec := doFrom(t, h, addr, tc.method, tc.path); rec.Code != tc.status {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, rec.Code, tc.status)
		}
	}
}

func TestConcurrentRequestsFromOneClientGetExactlyTheRateLimit(t *testing.T) {
	h := shortlinks.NewHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	var wg sync.WaitGroup
	var found, refused atomic.Int32
	for range 200 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch doFrom(t, h, "192.0.2.1:1234", http.MethodGet, "/"+code).Code {
			case http.StatusFound:
				found.Add(1)
			case http.StatusTooManyRequests:
				refused.Add(1)
			}
		}()
	}
	wg.Wait()

	if found.Load() != 60 || refused.Load() != 140 {
		t.Errorf("302s = %d, 429s = %d, want 60 and 140", found.Load(), refused.Load())
	}
	if v := visitsOf(t, h, code); v != 60 {
		t.Errorf("visits = %v, want 60", v)
	}
}

// fakeClock is a clock the test moves by hand; requests are made one at a time.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) advance(d time.Duration) { c.now = c.now.Add(d) }

func newClockedHandler() (http.Handler, *fakeClock) {
	c := &fakeClock{now: time.Date(2026, 1, 1, 12, 0, 30, 0, time.UTC)}
	return shortlinks.NewHandler(shortlinks.WithClock(c.Now)), c
}

func retryAfter(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	return rec.Header().Get("Retry-After")
}

func TestRetryAfterIsTheWholeSecondsLeftInTheClientsWindow(t *testing.T) {
	for _, tc := range []struct {
		after time.Duration
		want  string
	}{
		{0, "60"},
		{29800 * time.Millisecond, "31"},
		{59500 * time.Millisecond, "1"},
	} {
		h, clock := newClockedHandler()
		code := createLink(t, h, `{"target":"https://example.com"}`)
		useUpBudget(t, h, "192.0.2.1:1234", code)
		clock.advance(tc.after)

		rec := doFrom(t, h, "192.0.2.1:1234", http.MethodGet, "/"+code)
		if got := retryAfter(t, rec); got != tc.want {
			t.Errorf("Retry-After at +%v = %q, want %q", tc.after, got, tc.want)
		}
	}
}

func TestRetryAfterDependsOnTheClientsOwnWindow(t *testing.T) {
	h, clock := newClockedHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)
	useUpBudget(t, h, "192.0.2.1:1234", code)
	clock.advance(20 * time.Second)
	useUpBudget(t, h, "198.51.100.7:1234", code)

	a := retryAfter(t, doFrom(t, h, "192.0.2.1:1234", http.MethodGet, "/"+code))
	b := retryAfter(t, doFrom(t, h, "198.51.100.7:1234", http.MethodGet, "/"+code))
	if a != "40" || b != "60" {
		t.Errorf("Retry-After A=%q B=%q, want 40 and 60", a, b)
	}
}

func TestAWindowThatHasPassedStartsAFreshBudget(t *testing.T) {
	h, clock := newClockedHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)
	useUpBudget(t, h, "192.0.2.1:1234", code)

	clock.advance(59*time.Second + 999*time.Millisecond)
	if rec := doFrom(t, h, "192.0.2.1:1234", http.MethodGet, "/"+code); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("just before the window ends: status = %d, want 429", rec.Code)
	}
	clock.advance(time.Millisecond)
	// The window is anchored at the Client's first request (12:00:30), not a minute boundary.
	useUpBudget(t, h, "192.0.2.1:1234", code)
	if got := visitsOf(t, h, code); got != 120 {
		t.Errorf("visits = %v, want 120", got)
	}
}

// fillClients makes one request from each of 10,000 distinct Clients so the
// table is full of live Clients. The first Client's window starts at the
// clock's current time; the other 9,999 start 10 s later.
func fillClients(t *testing.T, h http.Handler, clock *fakeClock, code string) {
	t.Helper()
	for i := range 10000 {
		if i == 1 {
			clock.advance(10 * time.Second)
		}
		rec := doFrom(t, h, clientAddr(i), http.MethodGet, "/"+code)
		if rec.Code != http.StatusFound {
			t.Fatalf("Client %d = %d, want 302", i, rec.Code)
		}
	}
}

func clientAddr(i int) string {
	return fmt.Sprintf("10.%d.%d.%d:1000", i>>16&255, i>>8&255, i&255)
}

func TestANewClientIsRefusedWhenTheTableIsFull(t *testing.T) {
	h, clock := newClockedHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)
	fillClients(t, h, clock, code)
	clock.advance(10 * time.Second) // 20 s after the earliest window began

	rec := doFrom(t, h, "203.0.113.9:1000", http.MethodGet, "/"+code)
	if got := retryAfter(t, rec); got != "40" {
		t.Errorf("Retry-After = %q, want 40 (earliest window ends 60 s after it began)", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := rec.Header().Get("Location"); got != "" {
		t.Errorf("Location = %q, want none", got)
	}
	if got := decode(t, rec)["error"]; got != "too many requests" {
		t.Errorf("error = %v, want \"too many requests\"", got)
	}
	if v := visitsOf(t, h, code); v != 10000 {
		t.Errorf("visits = %v, want 10000", v)
	}
}

func TestATrackedClientIsServedWhileTheTableIsFull(t *testing.T) {
	h, clock := newClockedHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)
	fillClients(t, h, clock, code)

	if rec := doFrom(t, h, "203.0.113.9:1000", http.MethodGet, "/"+code); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("new Client = %d, want 429", rec.Code)
	}
	for i := 2; i <= 60; i++ {
		if rec := doFrom(t, h, clientAddr(0), http.MethodGet, "/"+code); rec.Code != http.StatusFound {
			t.Fatalf("tracked Client request %d = %d, want 302", i, rec.Code)
		}
	}
	if rec := doFrom(t, h, clientAddr(0), http.MethodGet, "/"+code); rec.Code != http.StatusTooManyRequests {
		t.Errorf("tracked Client request 61 = %d, want 429", rec.Code)
	}
}

func TestExpiredClientsAreEvictedToAdmitANewClient(t *testing.T) {
	h, clock := newClockedHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)
	fillClients(t, h, clock, code)

	clock.advance(time.Minute)
	if rec := doFrom(t, h, "203.0.113.9:1000", http.MethodGet, "/"+code); rec.Code != http.StatusFound {
		t.Errorf("new Client after the windows passed = %d, want 302", rec.Code)
	}
}

func TestAllowedRequestsHaveNoRetryAfter(t *testing.T) {
	h, _ := newClockedHandler()
	code := createLink(t, h, `{"target":"https://example.com"}`)

	rec := doFrom(t, h, "192.0.2.1:1234", http.MethodGet, "/"+code)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want none", got)
	}
}
