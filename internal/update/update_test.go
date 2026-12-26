package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want string
	}{
		{"0.2.0", "0.2.0"},
		{"v0.2.0", "0.2.0"},
		{"V1.3.4", "1.3.4"},
		{"0.2.0 (abc1234, 2026-12-26T00:00:00Z)", "0.2.0"},
		{"  v0.2.1-rc.1  ", "0.2.1-rc.1"},
		{"dev", "dev"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := NormalizeVersion(tc.in); got != tc.want {
			t.Errorf("NormalizeVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		current string
		latest  string
		wantCmp int
		wantOK  bool
	}{
		{"0.2.0", "0.2.0", 0, true},
		{"v0.2.0", "0.2.0", 0, true},
		{"0.2.0 (abc1234, 2026-12-26T00:00:00Z)", "v0.2.1", -1, true},
		{"0.1.0", "0.2.0", -1, true},
		{"0.3.0", "0.2.0", 1, true},
		{"0.2.0-rc.1", "0.2.0", -1, true},
		{"0.2.0-rc.1", "0.2.0-rc.2", -1, true},
		{"0.2.0-rc.10", "0.2.0-rc.2", 1, true},
		{"0.2.0-alpha.1", "0.2.0-beta.1", -1, true},
		{"0.2.0+build.1", "0.2.0+build.2", 0, true},
		{"dev", "0.2.0", 0, false},
		{"0.2.0", "not-a-version", 0, false},
		{"", "0.2.0", 0, false},
	}
	for _, tc := range tests {
		cmp, ok := CompareVersions(tc.current, tc.latest)
		if cmp != tc.wantCmp || ok != tc.wantOK {
			t.Errorf("CompareVersions(%q, %q) = (%d, %v), want (%d, %v)",
				tc.current, tc.latest, cmp, ok, tc.wantCmp, tc.wantOK)
		}
	}
}

func TestCheckWithClient(t *testing.T) {
	t.Parallel()

	t.Run("UpdateAvailable", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Accept") != "application/vnd.github+json" {
				t.Errorf("unexpected Accept header: %q", r.Header.Get("Accept"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v0.3.0","html_url":"https://github.com/Abdullah-Hamad-Almousa/MAIClock/releases/tag/v0.3.0","draft":false}`))
		}))
		defer srv.Close()

		res, err := CheckWithClient(context.Background(), "0.2.0", srv.Client(), srv.URL)
		if err != nil {
			t.Fatalf("CheckWithClient err = %v", err)
		}
		if !res.UpdateAvailable || res.LatestVersion != "0.3.0" || res.CurrentVersion != "0.2.0" {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("UpToDate", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"tag_name":"v0.2.0","html_url":"https://github.com/Abdullah-Hamad-Almousa/MAIClock/releases/tag/v0.2.0"}`))
		}))
		defer srv.Close()

		res, err := CheckWithClient(context.Background(), "0.2.0", srv.Client(), srv.URL)
		if err != nil {
			t.Fatalf("CheckWithClient err = %v", err)
		}
		if res.UpdateAvailable || res.LatestVersion != "0.2.0" {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("NoReleases404", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		_, err := CheckWithClient(context.Background(), "0.2.0", srv.Client(), srv.URL)
		if !errors.Is(err, ErrNoReleases) {
			t.Fatalf("err = %v, want ErrNoReleases", err)
		}
	})

	t.Run("ServerError", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		if _, err := CheckWithClient(context.Background(), "0.2.0", srv.Client(), srv.URL); err == nil {
			t.Fatal("expected error for HTTP 500")
		}
	})

	t.Run("MalformedJSON", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{invalid`))
		}))
		defer srv.Close()

		if _, err := CheckWithClient(context.Background(), "0.2.0", srv.Client(), srv.URL); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})

	t.Run("CanceledContext", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"tag_name":"v0.3.0"}`))
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := CheckWithClient(ctx, "0.2.0", srv.Client(), srv.URL); err == nil {
			t.Fatal("expected error for canceled context")
		}
	})
}
