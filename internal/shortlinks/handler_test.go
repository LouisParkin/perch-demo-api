package shortlinks_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestHandlerWithClockOptionBehavesNormally(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	h := shortlinks.NewHandler(shortlinks.WithClock(func() time.Time { return now }))

	code := createLink(t, h, `{"target":"https://example.com/docs"}`)

	rec := do(t, h, http.MethodGet, "/"+code, "")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "https://example.com/docs" {
		t.Errorf("Location = %q, want the Target", got)
	}
}
