package tunnel

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDialSignature(t *testing.T) {
	key := []byte("secret")
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := SignDial(key, ts, KindWorkspace, "demo", "127.0.0.1:22")
	if !VerifyDial(key, ts, KindWorkspace, "demo", "127.0.0.1:22", sig) {
		t.Fatal("valid signature rejected")
	}
	if VerifyDial(key, ts, KindWorkspace, "other", "127.0.0.1:22", sig) {
		t.Fatal("signature accepted for another workspace")
	}
	if VerifyDial([]byte("other"), ts, KindWorkspace, "demo", "127.0.0.1:22", sig) {
		t.Fatal("signature accepted with another key")
	}
}

func TestDialSignatureRejectsOldRequests(t *testing.T) {
	key := []byte("secret")
	text := strconv.FormatInt(time.Now().Add(-2*time.Minute).Unix(), 10)
	sig := SignDial(key, text, KindWorkspace, "demo", "target")
	if VerifyDial(key, text, KindWorkspace, "demo", "target", sig) {
		t.Fatal("stale signature accepted")
	}
}

type staticPresence struct {
	address string
}

func (p staticPresence) Claim(context.Context, string, string, string) error { return nil }
func (p staticPresence) Release(context.Context, string, string) error       { return nil }
func (p staticPresence) Lookup(context.Context, string, string) (string, bool, error) {
	return p.address, p.address != "", nil
}

func TestPeerRegionDialerUsesPeerPresence(t *testing.T) {
	key := []byte("peer-secret")
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := r.Header.Get("X-Poddy-Dial-Kind")
		encodedName := r.Header.Get("X-Poddy-Dial-Name")
		target := r.Header.Get("X-Poddy-Dial-Target")
		timestamp := r.Header.Get("X-Poddy-Dial-Time")
		signature := r.Header.Get("X-Poddy-Dial-Auth")
		nameBytes, err := base64.RawURLEncoding.DecodeString(encodedName)
		if err != nil || !VerifyDial(key, timestamp, kind, string(nameBytes), target, signature) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if kind != KindRegion || string(nameBytes) != "eu" || target != "tcp:app:22" {
			http.Error(w, "unexpected peer request", http.StatusBadRequest)
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "streaming is not supported", http.StatusInternalServerError)
			return
		}
		conn, buffered, err := hijacker.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = buffered.Flush()
		_, _ = conn.Write([]byte("peer-ok"))
	}))
	defer peer.Close()

	dialer := &PeerRegionDialer{
		Presence: staticPresence{address: strings.TrimPrefix(peer.URL, "http://")},
		Address:  "127.0.0.1:1",
		Key:      key,
	}
	if !dialer.Connected("eu") {
		t.Fatal("peer region presence was not reported as connected")
	}
	conn, err := dialer.Dial(context.Background(), "eu", "tcp:app:22")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "peer-ok" {
		t.Fatalf("peer data = %q", got)
	}
}

func TestPeerRegionDialerRejectsSelfPresence(t *testing.T) {
	dialer := &PeerRegionDialer{
		Presence: staticPresence{address: "127.0.0.1:8080"},
		Address:  "127.0.0.1:8080",
		Key:      []byte("peer-secret"),
	}
	if dialer.Connected("eu") {
		t.Fatal("self presence reported as a peer")
	}
	if _, err := dialer.Dial(context.Background(), "eu", "tcp:app:22"); err == nil {
		t.Fatal("dial succeeded with only self presence")
	}
}
