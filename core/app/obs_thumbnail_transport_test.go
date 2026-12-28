package app

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func testObsThumbnailJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestOBSThumbnailValidJPEG(t *testing.T) {
	p := testObsThumbnailJPEG(t, 4, 5)
	if !obsThumbnailValidJPEG(p) || obsThumbnailValidJPEG(p[:len(p)-2]) ||
		obsThumbnailValidJPEG(testObsThumbnailJPEG(t, 1921, 1)) || obsThumbnailValidJPEG([]byte("image/jpeg")) {
		t.Fatal("wrong JPEG validation result")
	}
}

func TestOBSThumbnailTransport(t *testing.T) {
	s := newTestServer(t)
	id := strings.Repeat("a", 32)
	host := "127.0.0.1:" + strconv.Itoa(s.Port())
	channel := "thumbnail-test-channel"
	current := true
	ticket, ok := s.obsThumbnailCaptures.reserve(id, channel, func() bool { return current })
	if !ok {
		t.Fatal("reservation failed")
	}
	t.Cleanup(func() {
		s.obsThumbnailCaptures.mu.Lock()
		defer s.obsThumbnailCaptures.mu.Unlock()
		if slot := s.obsThumbnailCaptures.jobs[id]; slot != nil {
			slot.timer.Stop()
			delete(s.obsThumbnailCaptures.jobs, id)
		}
	})
	jpg := testObsThumbnailJPEG(t, 4, 5)
	call := func(step, key, host, from, origin, scope string, body []byte, length int64) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/obs-plugin/thumbnail/"+step, bytes.NewReader(body))
		r.SetPathValue("step", step)
		r.RemoteAddr = from + ":13131"
		r.Header.Set("X-Requested-With", "ChzzkDock")
		r.Header.Set(obsThumbnailJob, id)
		r.Header.Set(obsThumbnailKey, key)
		r.Header.Set(obsThumbnailUser, scope)
		r.Header.Set("Origin", origin)
		if step == "write" {
			r.Header.Set("Content-Type", "image/jpeg")
		}
		r.ContentLength = length
		w := httptest.NewRecorder()
		s.handleOBSPluginThumbnail(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, expected int) {
		t.Helper()
		if w.Code != expected {
			t.Fatalf("status %d, want %d", w.Code, expected)
		}
	}
	n := int64(len(jpg))
	loop := "127.0.0.1"
	check(call("write", ticket.Writer, host, "192.0.2.3", "", "", jpg, n), http.StatusForbidden)
	check(call("write", ticket.Writer, "example.invalid", loop, "", "", jpg, n), http.StatusForbidden)
	check(call("write", ticket.Writer, host, loop, "https://example.invalid", "", jpg, n), http.StatusForbidden)
	check(call("write", ticket.Writer, host, loop, "", "", jpg, obsThumbnailLimit+1), http.StatusRequestEntityTooLarge)
	check(call("write", ticket.Reader, host, loop, "", "", jpg, n), http.StatusNotFound)
	check(call("read", ticket.Reader, host, loop, "http://"+host, channel, nil, 0), http.StatusNotFound)
	check(call("write", ticket.Writer, host, loop, "", "", jpg, n), http.StatusNoContent)
	check(call("write", ticket.Writer, host, loop, "", "", jpg, n), http.StatusNotFound)
	check(call("read", ticket.Reader, host, loop, "https://example.invalid", channel, nil, 0), http.StatusForbidden)
	check(call("read", ticket.Writer, host, loop, "http://"+host, channel, nil, 0), http.StatusNotFound)
	check(call("read", ticket.Reader, host, loop, "http://"+host, "different-channel", nil, 0), http.StatusNotFound)
	out := call("read", ticket.Reader, host, loop, "http://"+host, channel, nil, 0)
	check(out, http.StatusOK)
	if !bytes.Equal(out.Body.Bytes(), jpg) || out.Header().Get("Content-Type") != "image/jpeg" || out.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("wrong image bytes or response headers")
	}
	check(call("read", ticket.Reader, host, loop, "http://"+host, channel, nil, 0), http.StatusNotFound)
	ticket, ok = s.obsThumbnailCaptures.reserve(id, channel, func() bool { return current })
	if !ok {
		t.Fatal("second reservation failed")
	}
	check(call("write", ticket.Writer, host, loop, "", "", jpg, n), http.StatusNoContent)
	current = false
	out = call("read", ticket.Reader, host, loop, "http://"+host, channel, nil, 0)
	check(out, http.StatusConflict)
	if out.Body.Len() != 0 {
		t.Fatal("stale account received data")
	}
}
