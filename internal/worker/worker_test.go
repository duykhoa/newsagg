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

func TestDefaultSourceCategories(t *testing.T) {
	want := map[string]string{
		"Hacker News":      "tech news",
		"Lobsters":         "tech news",
		"TLDR":             "tech news",
		"BleepingComputer": "security",
		"KrebsOnSecurity":  "security",
	}

	if len(DefaultSources) != len(want) {
		t.Fatalf("sources = %d, want %d", len(DefaultSources), len(want))
	}
	for _, src := range DefaultSources {
		if got := src.Category; got != want[src.Name] {
			t.Errorf("%s category = %q, want %q", src.Name, got, want[src.Name])
		}
		if src.FetchFn == nil {
			t.Errorf("%s has no fetcher", src.Name)
		}
	}

	if contentFnFor("BleepingComputer") == nil {
		t.Error("BleepingComputer has no content fetcher")
	}
	if contentFnFor("KrebsOnSecurity") == nil {
		t.Error("KrebsOnSecurity has no content fetcher")
	}
}
