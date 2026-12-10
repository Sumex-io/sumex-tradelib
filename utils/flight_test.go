package utils

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFlightSharesOneCallPerKey(t *testing.T) {
	var f Flight[int]
	var calls atomic.Int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]int, 8)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v, err := f.Do(context.Background(), "k", func(context.Context) (int, error) {
				calls.Add(1)
				<-release
				return 42, nil
			})
			if err != nil {
				t.Error(err)
			}
			results[i] = v
		}(i)
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
	for _, v := range results {
		if v != 42 {
			t.Fatalf("results = %v", results)
		}
	}
}

func TestFlightKeepsKeysApartAndDoesNotCacheResults(t *testing.T) {
	var f Flight[string]
	var calls atomic.Int32
	fn := func(v string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { calls.Add(1); return v, nil }
	}
	a, _ := f.Do(context.Background(), "a", fn("A"))
	b, _ := f.Do(context.Background(), "b", fn("B"))
	a2, _ := f.Do(context.Background(), "a", fn("A2"))
	if a != "A" || b != "B" || a2 != "A2" || calls.Load() != 3 {
		t.Fatalf("got %q %q %q after %d calls", a, b, a2, calls.Load())
	}
}

func TestFlightWaiterCancelDoesNotCancelTheSharedCall(t *testing.T) {
	var f Flight[int]
	release := make(chan struct{})
	var sharedCancelled atomic.Bool
	done := make(chan int)
	go func() {
		v, _ := f.Do(context.Background(), "k", func(ctx context.Context) (int, error) {
			<-release
			sharedCancelled.Store(ctx.Err() != nil)
			return 7, nil
		})
		done <- v
	}()
	time.Sleep(20 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Do(ctx, "k", func(context.Context) (int, error) { return 0, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter err = %v", err)
	}
	close(release)
	if v := <-done; v != 7 {
		t.Fatalf("leader got %d", v)
	}
	if sharedCancelled.Load() {
		t.Fatal("the shared call was cancelled by a waiter")
	}
}

func TestFlightPropagatesErrors(t *testing.T) {
	var f Flight[int]
	boom := errors.New("boom")
	if _, err := f.Do(context.Background(), "k", func(context.Context) (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
