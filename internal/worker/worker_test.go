package worker

import (
	"testing"
	"time"
)

func TestBackoffDelay(t *testing.T) {
	cases := []struct {
		retry int
		want  time.Duration
	}{
		{retry: 0, want: 5 * time.Second},
		{retry: 1, want: 5 * time.Second},
		{retry: 2, want: 10 * time.Second},
		{retry: 3, want: 20 * time.Second},
		{retry: 100, want: 5 * time.Minute},
	}

	for _, tc := range cases {
		if got := backoffDelay(tc.retry); got != tc.want {
			t.Errorf("backoffDelay(%d) = %v, want %v", tc.retry, got, tc.want)
		}
	}
}

func TestFetchFnForUnknown(t *testing.T) {
	if fn := fetchFnFor("does-not-exist"); fn != nil {
		t.Fatal("expected nil fetcher for unknown source")
	}
}
