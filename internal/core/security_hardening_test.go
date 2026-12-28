package core

import (
	"bytes"
	"errors"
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
