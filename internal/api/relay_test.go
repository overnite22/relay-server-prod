package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/overnite22/relay-public/internal/store"
)

func pairDevice(t *testing.T, e *env) (id, token string) {
	t.Helper()
	var created struct {
		Device store.Device `json:"device"`
		Token  string       `json:"token"`
	}
	if code := e.do("POST", "/api/devices", map[string]string{"name": "poste"}, &created); code != http.StatusCreated {
		t.Fatal("appairage", code)
	}
	return created.Device.ID, created.Token
}

func echoServer(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func relayTo(e *env, token, id, query string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+"/api/entries/"+id+"/relay"+query, &websocket.DialOptions{HTTPHeader: h, Subprotocols: []string{"relay-tcp"}})
}

func saveEntry(t *testing.T, e *env, in store.Entry) store.Entry {
	t.Helper()
	out, err := e.st.SaveEntry(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRelayTransfersBothWays(t *testing.T) {
	e := newEnv(t, "")
	e.api.pingEvery = 50 * time.Millisecond
	id, token := pairDevice(t, e)
	entry := saveEntry(t, e, store.Entry{Name: "srv-lab-01", Kind: store.KindSSH, Host: "127.0.0.1", Port: echoServer(t)})
	ws, _, err := relayTo(e, token, entry.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	sent := make([]byte, 3<<20)
	_, _ = rand.Read(sent)
	go func() { _, _ = conn.Write(sent) }()
	got := make([]byte, len(sent))
	if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, sent) {
		t.Fatal("octets altérés", err)
	}
	// Une connexion inactive survit à plusieurs signaux de maintien.
	idle := make(chan error, 1)
	go func() { b := make([]byte, 1); _, err := conn.Read(b); idle <- err }()
	select {
	case err := <-idle:
		t.Fatal("connexion inactive coupée", err)
	case <-time.After(400 * time.Millisecond):
	}
	// Révoquer l'appareil coupe la connexion en cours.
	if code := e.do("DELETE", "/api/devices/"+id, nil, nil); code != http.StatusNoContent {
		t.Fatal("révocation", code)
	}
	select {
	case err := <-idle:
		if err == nil {
			t.Fatal("octet inattendu")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("connexion maintenue après révocation")
	}
	var events []store.AuditEvent
	for range 50 {
		e.do("GET", "/api/audit", nil, &events)
		if len(events) > 0 && strings.Contains(events[0].Action+events[1].Action, "relay.close") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var opened, closed int
	for _, ev := range events {
		switch ev.Action {
		case "relay.open":
			opened++
		case "relay.close":
			closed++
			if !strings.Contains(ev.Detail, "6.0 Mio") {
				t.Fatal("volume", ev.Detail)
			}
		}
	}
	if opened != 1 || closed != 1 {
		t.Fatalf("journal : %d ouverture(s), %d fermeture(s)", opened, closed)
	}
}

func TestRelayRefusals(t *testing.T) {
	e := newEnv(t, "203.0.113.9:4822")
	_, token := pairDevice(t, e)
	port := echoServer(t)
	ssh := saveEntry(t, e, store.Entry{Name: "srv-lab-01", Kind: store.KindSSH, Host: "127.0.0.1", Port: port})
	closed := saveEntry(t, e, store.Entry{Name: "srv-lab-02", Kind: store.KindRDP, Host: "127.0.0.1", Port: 1})
	web := saveEntry(t, e, store.Entry{Name: "nas-lab", Kind: store.KindWeb, URL: "http://127.0.0.1:" + strconv.Itoa(port) + "/ui"})
	check := func(what, token, id, query string, want int) *http.Response {
		t.Helper()
		ws, resp, err := relayTo(e, token, id, query)
		if err == nil {
			ws.CloseNow()
			t.Fatal(what, "accepté")
		}
		if resp == nil || resp.StatusCode != want {
			t.Fatal(what, resp, err)
		}
		return resp
	}
	check("navigateur", "", ssh.ID, "", http.StatusForbidden)
	check("jeton inconnu", "rlt_"+strings.Repeat("A", 43), ssh.ID, "", http.StatusUnauthorized)
	check("entrée inconnue", token, "absente", "", http.StatusNotFound)
	check("port libre", token, ssh.ID, "?port=22", http.StatusForbidden)
	check("port web libre", token, web.ID, "?port=22", http.StatusForbidden)
	if r := check("port fermé", token, closed.ID, "", http.StatusFailedDependency); r.Header.Get("X-Relay-Status") != "refused" {
		t.Fatal(r.Header)
	}
	ws, _, err := relayTo(e, token, web.ID, "")
	if err != nil {
		t.Fatal("page web", err)
	}
	ws.CloseNow()
	e.api.relayLoopback = false
	check("boucle locale", token, ssh.ID, "", http.StatusForbidden)
	for addr, denied := range map[string]bool{
		"127.0.0.1:22": true, "[::1]:22": true, "[::ffff:127.0.0.1]:22": true, "169.254.169.254:80": true, "0.0.0.0:22": true,
		"203.0.113.9:4822": true, "203.0.113.9:22": false, "203.0.113.10:4822": false,
	} {
		ap := netip.MustParseAddrPort(addr)
		if e.api.relayDenied(ap.Addr(), ap.Port()) != denied {
			t.Error(addr, "refusé ?", !denied)
		}
	}
}

func TestRelayLimitsPerUser(t *testing.T) {
	var u relayUsage
	for range relayPerUser {
		if !u.take("a") {
			t.Fatal("refus trop tôt")
		}
	}
	if u.take("a") || !u.take("b") {
		t.Fatal("limite par utilisateur")
	}
	u.release("a")
	if !u.take("a") {
		t.Fatal("place non rendue")
	}
}
