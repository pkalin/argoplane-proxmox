package cache

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestGetKeepsValuesForTTL(t *testing.T) {
	t.Parallel()
	c := New(10*time.Second, time.Second, 10)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	calls := 0
	load := func(context.Context) (int, int, error) { calls++; return calls, 1, nil }
	ctx, hits := Counting(t.Context())

	for i, want := range []int{1, 1, 2} {
		if i == 2 {
			now = now.Add(10 * time.Second)
		}
		if got, err := Get(ctx, c, "k", load); err != nil || got != want {
			t.Fatalf("read %d: %d %v, want %d", i, got, err, want)
		}
	}
	if hits() != 1 {
		t.Errorf("hits = %d, want 1", hits())
	}
}

func TestGetDoesNotKeepErrors(t *testing.T) {
	t.Parallel()
	c := New(time.Minute, time.Second, 10)
	calls := 0
	load := func(context.Context) (int, int, error) {
		calls++
		if calls == 1 {
			return 0, 0, errors.New("down")
		}
		return 7, 1, nil
	}
	if _, err := Get(t.Context(), c, "k", load); err == nil {
		t.Fatal("no error")
	}
	if got, err := Get(t.Context(), c, "k", load); err != nil || got != 7 {
		t.Fatalf("%d %v", got, err)
	}
}

func TestGetSharesOneCallThatOutlivesItsCaller(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		c := New(time.Minute, time.Minute, 10)
		calls := 0
		release := make(chan struct{})
		load := func(ctx context.Context) (int, int, error) {
			calls++
			select {
			case <-release:
				return 7, 1, nil
			case <-ctx.Done():
				return 0, 0, ctx.Err()
			}
		}
		first, leave := context.WithCancel(t.Context())
		firstErr := make(chan error)
		go func() {
			_, err := Get(first, c, "k", load)
			firstErr <- err
		}()
		synctest.Wait()
		second, hits := Counting(t.Context())
		got := make(chan int)
		go func() {
			v, _ := Get(second, c, "k", load)
			got <- v
		}()
		synctest.Wait()

		leave()
		if err := <-firstErr; !errors.Is(err, context.Canceled) {
			t.Errorf("first caller: %v", err)
		}
		close(release)
		if v := <-got; v != 7 || calls != 1 || hits() != 1 {
			t.Errorf("value %d, calls %d, hits %d", v, calls, hits())
		}
	})
}

func TestSharedCallHasADeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		c := New(time.Minute, time.Second, 10)
		_, err := Get(t.Context(), c, "k", func(ctx context.Context) (int, int, error) {
			<-ctx.Done()
			return 0, 0, ctx.Err()
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error %v", err)
		}
	})
}

func TestSizeIsBounded(t *testing.T) {
	t.Parallel()
	c := New(time.Minute, time.Second, 10)
	put := func(key string, size int) {
		_, err := Get(t.Context(), c, key, func(context.Context) (int, int, error) { return 0, size, nil })
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"a", "b", "c", "d"} {
		put(k, 4)
	}
	if c.size != 8 || len(c.items) != 2 {
		t.Errorf("size %d, items %d", c.size, len(c.items))
	}
	put("big", 11)
	if _, ok := c.items["big"]; ok {
		t.Error("kept a value larger than the cache")
	}
}

func TestNilCacheReadsEveryTime(t *testing.T) {
	t.Parallel()
	c := New(0, time.Second, 10)
	calls := 0
	for range 2 {
		if _, err := Get(t.Context(), c, "k", func(context.Context) (int, int, error) { calls++; return 0, 1, nil }); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Errorf("calls = %d", calls)
	}
}
