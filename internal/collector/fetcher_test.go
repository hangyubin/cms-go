package collector

import (
	"context"
	"sync"
	"testing"
)

func TestRandomUserAgentInPool(t *testing.T) {
	for i := 0; i < 200; i++ {
		ua := randomUserAgent()
		found := false
		for _, candidate := range userAgents {
			if candidate == ua {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("随机 UA 不在预定义池内: %q", ua)
		}
	}
}

func TestRandomAndJitterConcurrentNoRace(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var wg sync.WaitGroup
	for i := 0; i < 80; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = randomUserAgent()
			_ = sleepJitter(ctx, 1)
		}()
	}
	wg.Wait()
}
