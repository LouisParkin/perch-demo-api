package shortlinks_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestNewClientsAreRefusedWhileTenThousandLiveClientsAreTracked(t *testing.T) {
	h, clock := newLimitedHandler(t)
	code := createLink(t, h, body)
	addr := func(i int) string { return fmt.Sprintf("10.%d.%d.%d:4000", i>>16, (i>>8)&255, i&255) }

	for i := range 10000 {
		if rec := doFrom(t, h, addr(i), http.MethodGet, "/"+code); rec.Code != http.StatusFound {
			t.Fatalf("client %d: status = %d, want 302", i, rec.Code)
		}
	}

	newcomer := addr(10000)
	secs := assertRefused(t, doFrom(t, h, newcomer, http.MethodGet, "/"+code))
	if secs != 60 {
		t.Errorf("Retry-After = %d, want 60", secs)
	}

	if rec := doFrom(t, h, addr(0), http.MethodGet, "/"+code); rec.Code != http.StatusFound {
		t.Errorf("tracked client with the cap full: status = %d, want 302", rec.Code)
	}

	clock.Advance(time.Duration(secs) * time.Second)
	if rec := doFrom(t, h, newcomer, http.MethodGet, "/"+code); rec.Code != http.StatusFound {
		t.Errorf("new client after Retry-After: status = %d, want 302", rec.Code)
	}
}
