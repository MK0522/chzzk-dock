package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func deckBridgeACLError(sd *windows.SECURITY_DESCRIPTOR, userSID *windows.SID) error {
	control, _, err := sd.Control()
	if err != nil {
		return fmt.Errorf("read security descriptor control: %w", err)
	}
	if control&windows.SE_DACL_PRESENT == 0 {
		return fmt.Errorf("DACL is absent")
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return fmt.Errorf("DACL is not protected")
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read DACL: %w", err)
	}
	if dacl == nil {
		return fmt.Errorf("DACL is null")
	}
	if dacl.AceCount != 1 {
		return fmt.Errorf("DACL has %d ACEs, want 1", dacl.AceCount)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		return fmt.Errorf("read DACL ACE: %w", err)
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
		return fmt.Errorf("ACE type = %#x, want Allow", ace.Header.AceType)
	}
	if ace.Header.AceFlags != 0 {
		return fmt.Errorf("ACE flags = %#x, want explicit and non-inheritable", ace.Header.AceFlags)
	}
	const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
	if ace.Mask != fileAllAccess {
		return fmt.Errorf("ACE mask = %#x, want %#x (FILE_ALL_ACCESS)", ace.Mask, fileAllAccess)
	}
	// The access-allowed ACE stores a variable-length SID starting at SidStart.
	if int(ace.Header.AceSize) != int(unsafe.Offsetof(ace.SidStart))+userSID.Len() {
		return fmt.Errorf("ACE SID length differs from the process user SID length")
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !sid.IsValid() || !sid.Equals(userSID) {
		return fmt.Errorf("ACE SID does not match the process user")
	}
	return nil
}

func TestDeckBridgeACL(t *testing.T) {
	systemSID, err := windows.StringToSid("S-1-5-18")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, sddl, wantErr string
	}{
		{"same SID in numeric form", "D:P(A;;FA;;;S-1-5-18)", ""},
		{"same SID as well-known alias", "D:P(A;;FA;;;SY)", ""},
		{"extra Everyone read", "D:P(A;;FA;;;SY)(A;;FR;;;WD)", "DACL has 2 ACEs"},
		{"wrong SID", "D:P(A;;FA;;;WD)", "ACE SID does not match"},
		{"deny", "D:P(D;;FA;;;SY)", "want Allow"},
		{"unprotected", "D:(A;;FA;;;SY)", "DACL is not protected"},
		{"inherited", "D:P(A;ID;FA;;;SY)", "want explicit"},
		{"wrong mask", "D:P(A;;FR;;;SY)", "FILE_ALL_ACCESS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(tc.sddl)
			if err != nil {
				t.Fatal(err)
			}
			err = deckBridgeACLError(sd, systemSID)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ACL check returned %v; want %q", err, tc.wantErr)
			}
		})
	}
}

func TestDeckBridge(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	b, err := publishDeckBridge(dir, 51011, func(ctx context.Context, c DeckCommand) any { calls++; return map[string]any{"ok": true} })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	raw, err := os.ReadFile(b.path)
	var d deckDescriptor
	if err != nil || json.Unmarshal(raw, &d) != nil || d.Secret == "" || d.PID != os.Getpid() || d.Port != 51011 {
		t.Fatal("descriptor")
	}
	sd, err := windows.GetNamedSecurityInfo(b.path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	usr, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// SDDL can abbreviate a SID; keep the old predicates only as diagnostics.
	acl := sd.String()
	legacySID := strings.Contains(acl, usr.User.Sid.String())
	legacySingleACE := strings.Count(acl, "(") == 1
	legacyProtected := strings.HasPrefix(acl, "D:P")
	if err := deckBridgeACLError(sd, usr.User.Sid); err != nil {
		t.Errorf("not a user-only protected ACL: %v (old SDDL check: sid=%t single=%t protected=%t)", err, legacySID, legacySingleACE, legacyProtected)
	} else if !legacySID || !legacySingleACE || !legacyProtected {
		t.Logf("ACL is correct despite old SDDL check: sid=%t single=%t protected=%t", legacySID, legacySingleACE, legacyProtected)
	}
	sign := func(nonce, s string) string {
		key, _ := hex.DecodeString(d.Secret)
		h := hmac.New(sha256.New, key)
		fmt.Fprintf(h, "%s\n%s\n%s", d.Instance, nonce, s)
		return hex.EncodeToString(h.Sum(nil))
	}
	tick := time.Now().UnixMilli()
	test := func(index int, variant string, want int) {
		nonce := fmt.Sprintf("%032x", index)
		at := tick
		if variant == "late" {
			at -= 36000
		}
		body := fmt.Sprintf(`{"at":%d,"action":"state","groups":["chat"]}`, at)
		sent := body
		if variant == "alter" {
			sent = body + " "
		}
		req := httptest.NewRequest("POST", "http://127.0.0.1:51011/streamdeck/v1", strings.NewReader(sent))
		req.RemoteAddr = "127.0.0.1:51012"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Deck-Instance", d.Instance)
		req.Header.Set("X-Deck-Nonce", nonce)
		req.Header.Set("X-Deck-Signature", sign(nonce, body))
		switch variant {
		case "lan":
			req.RemoteAddr = "192.0.2.1:51000"
		case "browser":
			req.Header.Set("Origin", "http://127.0.0.1:51011")
		case "host":
			req.Host = "localhost:1234"
		case "old":
			req.Header.Set("X-Deck-Instance", "old")
		case "none":
			req.Header.Del("X-Deck-Signature")
		}
		res := httptest.NewRecorder()
		b.ServeHTTP(res, req)
		if res.Code != want {
			t.Errorf("%s got %d want %d", variant, res.Code, want)
		}
		if want == 200 && res.Header().Get("X-Deck-Signature") != sign(nonce, res.Body.String()) {
			t.Error("response signature")
		}
	}
	for _, v := range []string{"lan", "browser", "host", "old", "none", "alter"} {
		test(1, v, 403)
	}
	test(1, "late", 400)
	test(1, "ok", 200)
	test(1, "replay", 400)
	if calls != 1 {
		t.Fatalf("ran %d commands", calls)
	}
	next, err := publishDeckBridge(dir, 51012, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	if _, err := os.Stat(next.path); err != nil {
		t.Error("old session removed new descriptor")
	}
	next.Close()
	if _, err := os.Stat(next.path); !os.IsNotExist(err) {
		t.Error("descriptor not removed")
	}
}

func TestDeckBridgeParsesNewSignedActions(t *testing.T) {
	var got []DeckCommand
	b, err := publishDeckBridge(t.TempDir(), 51019, func(_ context.Context, c DeckCommand) any {
		got = append(got, c)
		return map[string]any{"ok": true, "accountRevision": "22", "theme": "light"}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for i, body := range []string{
		string(',') + "\"action\":\"theme.set\",\"theme\":\"light\",\"expectedTheme\":\"dark\"}",
		string(',') + "\"action\":\"profile.switch\",\"profileId\":\"abcdefghijklmnop1234567890123456\",\"channelId\":\"saved-fixture-channel\",\"accountRevision\":\"20\"}",
	} {
		raw := fmt.Sprintf("{\"at\":%d", time.Now().UnixMilli()) + body
		nonce := fmt.Sprintf("%032x", i+3)
		r := httptest.NewRequest("POST", "http://127.0.0.1:51019/streamdeck/v1", strings.NewReader(raw))
		r.RemoteAddr = "127.0.0.1:62221"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Deck-Instance", b.descriptor.Instance)
		r.Header.Set("X-Deck-Nonce", nonce)
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("unsigned control accepted: %d", w.Code)
		}
		r.Body = io.NopCloser(strings.NewReader(raw))
		r.Header.Set("X-Deck-Signature", hex.EncodeToString(b.mac(nonce, []byte(raw))))
		w = httptest.NewRecorder()
		b.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("X-Deck-Signature") != hex.EncodeToString(b.mac(nonce, w.Body.Bytes())) {
			t.Fatalf("signed action failed: %d", w.Code)
		}
	}
	if len(got) != 2 || got[0].Theme != "light" || got[0].ExpectedTheme != "dark" || got[1].ProfileID != "abcdefghijklmnop1234567890123456" || got[1].AccountRevision != "20" {
		t.Fatalf("new commands not parsed: %+v", got)
	}
}
