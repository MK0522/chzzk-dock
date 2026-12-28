package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockSessionTokenValidation(t *testing.T) {
	restore := SetDockSessionTokenForTest("")
	defer restore()

	if err := InitDockSessionToken(); err != nil {
		t.Fatalf("InitDockSessionToken failed: %v", err)
	}
	tok := GetDockSessionToken()
	if len(tok) != 64 {
		t.Fatalf("expected 64 hex chars, got %d (%q)", len(tok), tok)
	}
	if !ValidateDockSessionToken(tok) {
		t.Fatal("expected exact token to validate")
	}
	if ValidateDockSessionToken("") || ValidateDockSessionToken(tok[:63]) || ValidateDockSessionToken(strings.Repeat("0", 64)) {
		t.Fatal("invalid token must be rejected")
	}
}

func TestReadBodyLimited(t *testing.T) {
	exact := bytes.Repeat([]byte("a"), 16)
	got, err := ReadBodyLimited(bytes.NewReader(exact), 16)
	if err != nil || !bytes.Equal(got, exact) {
		t.Fatalf("exact read failed: len=%d err=%v", len(got), err)
	}
	over := bytes.Repeat([]byte("a"), 17)
	if _, err := ReadBodyLimited(bytes.NewReader(over), 16); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("expected ErrBodyTooLarge, got %v", err)
	}
}

func TestValidateUpdaterRedirect(t *testing.T) {
	makeReq := func(rawURL string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	allowed := []string{
		"https://github.com/MK0522/chzzk-dock/releases/download/v1.0.0/setup.exe",
		"https://api.github.com/repos/MK0522/chzzk-dock/releases/latest",
		"https://objects.githubusercontent.com/github-production-release-asset/123",
		"https://release-assets.githubusercontent.com/github-production-release-asset/123",
		"https://media.githubusercontent.com/foo/bar",
	}
	for _, u := range allowed {
		if err := validateUpdaterRedirect(makeReq(u), nil); err != nil {
			t.Errorf("expected allowed redirect %q, got error: %v", u, err)
		}
	}

	blocked := []string{
		"http://github.com/MK0522/chzzk-dock/releases/download/v1.0.0/setup.exe",
		"http://objects.githubusercontent.com/asset",
		"https://evil.example.com/setup.exe",
		"https://evil-githubusercontent.com/asset",
		"https://githubusercontent.com.evil.com/asset",
		"https://user:pass@github.com/setup.exe",
		"https://.githubusercontent.com/asset",
	}
	for _, u := range blocked {
		if err := validateUpdaterRedirect(makeReq(u), nil); err == nil {
			t.Errorf("expected blocked redirect %q to return error", u)
		}
	}

	via := make([]*http.Request, 10)
	if err := validateUpdaterRedirect(makeReq(allowed[0]), via); err == nil {
		t.Fatal("expected redirect count limit (>=10) to be rejected")
	}
}

func TestDownloadUpdatePackageOnceNonPortableLimits(t *testing.T) {
	payload := []byte("fake-installer-bytes")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mismatch":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("longer-than-declared-payload"))
		case "/oversize":
			w.Header().Set("Content-Length", "200000000")
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	dst := filepath.Join(dir, "setup.exe")

	// Valid non-portable download succeeds and cleans up temp files.
	okInfo := UpdateInfo{
		Portable:    false,
		DownloadURL: srv.URL + "/ok",
		AssetSize:   int64(len(payload)),
		AssetDigest: digest,
	}
	if err := downloadUpdatePackageOnce(srv.Client(), okInfo, dst); err != nil {
		t.Fatalf("expected valid setup download to succeed, got %v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("expected downloaded file at %s: %v", dst, err)
	}
	matches, _ := filepath.Glob(dst + ".*.tmp")
	if len(matches) != 0 {
		t.Fatalf("expected temp files to be cleaned up, found %v", matches)
	}

	// Size mismatch rejected.
	mismatchInfo := UpdateInfo{
		Portable:    false,
		DownloadURL: srv.URL + "/mismatch",
		AssetSize:   int64(len(payload)),
		AssetDigest: digest,
	}
	if err := downloadUpdatePackageOnce(srv.Client(), mismatchInfo, filepath.Join(dir, "mismatch.exe")); err == nil {
		t.Fatal("expected size mismatch error")
	}

	// Oversize rejected.
	oversizeInfo := UpdateInfo{
		Portable:    false,
		DownloadURL: srv.URL + "/oversize",
		AssetSize:   0,
		AssetDigest: digest,
	}
	if err := downloadUpdatePackageOnce(srv.Client(), oversizeInfo, filepath.Join(dir, "oversize.exe")); err == nil {
		t.Fatal("expected oversize error")
	}
}
