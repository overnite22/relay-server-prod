package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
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

// device joue Relay Desktop : octets reçus, coupures et reprises.
type device struct {
	t     *testing.T
	e     *env
	token string
	path  string
	ws    *websocket.Conn
	hello relayHello
	got   []byte
	acked int64 // confirmés par le serveur
}

func (d *device) dial(query string) (*http.Response, error) {
	h := http.Header{"Authorization": {"Bearer " + d.token}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(d.e.srv.URL, "http")+d.path+query, &websocket.DialOptions{HTTPHeader: h, Subprotocols: []string{relayV2, relayV1}})
	if err != nil {
		return resp, err
	}
	ws.SetReadLimit(1 << 20)
	d.ws = ws
	typ, b, err := ws.Read(ctx)
	if err != nil || typ != websocket.MessageText || json.Unmarshal(b, &d.hello) != nil || d.hello.ID == "" {
		d.t.Fatal("premier message", typ, string(b), err)
	}
	return resp, nil
}

func (d *device) resume() (*http.Response, error) {
	return d.dial("?resume=" + d.hello.ID + "&received=" + strconv.Itoa(len(d.got)))
}

// read lit jusqu'à `total` octets ; confirme si `ack`.
func (d *device) read(total int, ack bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for len(d.got) < total {
		typ, b, err := d.ws.Read(ctx)
		if err != nil {
			return err
		}
		if typ == websocket.MessageText {
			d.acked, _ = strconv.ParseInt(strings.TrimPrefix(string(b), "a"), 10, 64)
			continue
		}
		d.got = append(d.got, b...)
		if ack {
			if err := d.ws.Write(ctx, websocket.MessageText, []byte("a"+strconv.Itoa(len(d.got)))); err != nil {
				return err
			}
		}
	}
	return nil
}

func TestRelayResumes(t *testing.T) {
	e := newEnv(t, "")
	_, token := pairDevice(t, e)
	entry := saveEntry(t, e, store.Entry{Name: "srv-lab-01", Kind: store.KindSSH, Host: "127.0.0.1", Port: echoServer(t)})
	d := &device{t: t, e: e, token: token, path: "/api/entries/" + entry.ID + "/relay"}
	if _, err := d.dial(""); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sent := make([]byte, 600<<10)
	_, _ = rand.Read(sent)
	pos := 0
	for cut := range 6 {
		end := pos + 100<<10
		for ; pos < end; pos += 10 << 10 {
			if err := d.ws.Write(ctx, websocket.MessageBinary, sent[pos:pos+10<<10]); err != nil {
				t.Fatal(err)
			}
		}
		// Coupure brutale après une partie des octets, confirmés une fois sur deux.
		if err := d.read(end-30<<10, cut%2 == 0); err != nil {
			t.Fatal(cut, err)
		}
		if cut != 3 { // l'ancien WebSocket peut sembler encore vivant au serveur
			d.ws.CloseNow()
		}
		if _, err := d.resume(); err != nil {
			t.Fatal("reprise", cut, err)
		}
		// Ce que le serveur n'a pas remis à la machine est renvoyé.
		pos = int(d.hello.Received)
	}
	for ; pos < len(sent); pos += 10 << 10 {
		if err := d.ws.Write(ctx, websocket.MessageBinary, sent[pos:min(len(sent), pos+10<<10)]); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.read(len(sent), true); err != nil || !bytes.Equal(d.got, sent) {
		t.Fatal("octets altérés après reprise", len(d.got), err)
	}
	other := *d
	if _, other.token = pairDevice(t, e); other.token == token {
		t.Fatal("jeton")
	}
	if r, err := other.resume(); err == nil || r.StatusCode != http.StatusGone {
		t.Fatal("reprise par un autre appareil", r)
	}
	// Fin voulue : plus de reprise possible.
	d.ws.Close(websocket.StatusNormalClosure, "")
	time.Sleep(50 * time.Millisecond)
	if r, err := d.resume(); err == nil || r.StatusCode != http.StatusGone {
		t.Fatal("reprise après la fin", r)
	}
}

// Une confirmation livrée en morceaux compte ; un compte impossible termine la
// connexion sans gêner les autres.
func TestRelayConfirmations(t *testing.T) {
	e := newEnv(t, "")
	_, token := pairDevice(t, e)
	entry := saveEntry(t, e, store.Entry{Name: "srv-lab-01", Kind: store.KindSSH, Host: "127.0.0.1", Port: echoServer(t)})
	path := "/api/entries/" + entry.ID + "/relay"
	ctx := context.Background()
	d := &device{t: t, e: e, token: token, path: path}
	if _, err := d.dial(""); err != nil {
		t.Fatal(err)
	}
	echo := func(d *device, s string) {
		t.Helper()
		if err := d.ws.Write(ctx, websocket.MessageBinary, []byte(s)); err != nil {
			t.Fatal(err)
		}
		if err := d.read(len(d.got)+len(s), false); err != nil {
			t.Fatal(err)
		}
	}
	echo(d, "douze octets")
	w, err := d.ws.Writer(ctx, websocket.MessageText)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"a", "1", "2"} {
		if _, err := io.WriteString(w, part); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	echo(d, "encore là")

	// Confirmations en avance sur l'envoi, pendant que les octets arrivent.
	l := newRelayLink(nil, "", "", nil)
	l.buf = make([]byte, 100)
	if !l.confirm(80) || l.confirm(79) || l.confirm(101) {
		t.Fatal("confirmation")
	}
	if !l.send(ctx, nil, false, 40, relayHello{}) || !l.mu.TryLock() {
		t.Fatal("confirmation en avance acceptée, ou verrou gardé")
	}
	l.mu.Unlock()
	if err := d.ws.Write(ctx, websocket.MessageText, []byte("a999999")); err != nil {
		t.Fatal(err)
	}
	if err := d.read(1<<20, false); err == nil {
		t.Fatal("compte impossible accepté")
	}
	if r, err := d.resume(); err == nil || r.StatusCode != http.StatusGone {
		t.Fatal("reprise après un compte impossible", r)
	}
	again := &device{t: t, e: e, token: token, path: path}
	if _, err := again.dial(""); err != nil {
		t.Fatal(err)
	}
	echo(again, "autre connexion")
}

// La machine termine pendant une coupure : ses derniers octets arrivent quand
// même, puis la connexion se ferme. Sans reprise, elle est abandonnée.
func TestRelayEndsWhileDetached(t *testing.T) {
	e := newEnv(t, "")
	_, token := pairDevice(t, e)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	say := make(chan string)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "début ")
			_, _ = io.WriteString(c, <-say)
			c.Close()
		}
	}()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	d := &device{t: t, e: e, token: token, path: "/api/relay"}
	if _, err := d.dial("?kind=ssh&host=127.0.0.1&port=" + port); err != nil {
		t.Fatal("connexion rapide", err)
	}
	if err := d.read(len("début "), true); err != nil {
		t.Fatal(err)
	}
	d.ws.CloseNow()
	say <- "fin"
	d.path = "/api/relay"
	if _, err := d.dial("?kind=ssh&host=127.0.0.1&port=" + port + "&resume=" + d.hello.ID + "&received=" + strconv.Itoa(len(d.got))); err != nil {
		t.Fatal("reprise", err)
	}
	if err := d.read(1000, true); websocket.CloseStatus(err) != websocket.StatusNormalClosure || string(d.got) != "début fin" {
		t.Fatalf("%q %v", d.got, err)
	}
	e.api.holdFor = 50 * time.Millisecond
	d.got = nil
	if _, err := d.dial("?kind=ssh&host=127.0.0.1&port=" + port); err != nil {
		t.Fatal(err)
	}
	d.ws.CloseNow()
	for range 100 {
		time.Sleep(20 * time.Millisecond)
		e.api.relays.mu.Lock()
		n, left := e.api.relays.total, len(e.api.relays.links)
		e.api.relays.mu.Unlock()
		if n == 0 && left == 0 {
			return
		}
	}
	t.Fatal("connexion gardée après le délai")
}

func TestRelayQuick(t *testing.T) {
	e := newEnv(t, "")
	_, token := pairDevice(t, e)
	d := &device{t: t, e: e, token: token, path: "/api/relay"}
	for _, q := range []string{"", "?host=srv-lab-01", "?host=a/b&port=22", "?host=&port=22", "?host=a&port=70000", "?host=a%20b&port=22"} {
		if r, err := d.dial(q); err == nil || r.StatusCode != http.StatusBadRequest {
			t.Fatal(q, r)
		}
	}
	if r, err := d.dial("?host=169.254.169.254&port=80"); err == nil || r.StatusCode != http.StatusForbidden {
		t.Fatal("métadonnées", r)
	}
	e.api.opt.NoQuickRelay = true
	if r, err := d.dial("?host=127.0.0.1&port=22"); err == nil || r.StatusCode != http.StatusForbidden {
		t.Fatal("désactivée", r)
	}
	if slices.Contains(e.api.features(), "relay-quick") {
		t.Fatal("fonction annoncée")
	}
}
