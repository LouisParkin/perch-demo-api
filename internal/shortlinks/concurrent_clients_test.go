package shortlinks_test

import (
	"net/http"
	"sync"
	"testing"
)

func TestConcurrentRequestsFromOneClientAreCountedExactly(t *testing.T) {
	h, _ := newLimitedHandler(t)
	code := createLink(t, h, `{"target":"https://example.com"}`)

	const requests = 100
	statuses := make([]int, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = doFrom(t, h, clientA, http.MethodGet, "/"+code).Code
		}()
	}
	wg.Wait()

	counts := map[int]int{}
	for _, status := range statuses {
		counts[status]++
	}
	if counts[http.StatusFound] != 60 || counts[http.StatusTooManyRequests] != 40 {
		t.Errorf("got %d redirects and %d refusals, want 60 and 40 (all statuses: %v)",
			counts[http.StatusFound], counts[http.StatusTooManyRequests], counts)
	}
	if visits := visitsOf(t, h, code); visits != float64(60) {
		t.Errorf("visits = %v, want 60", visits)
	}
}
