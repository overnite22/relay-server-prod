package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/overnite22/relay-public/internal/store"
)

func TestNetworkToolsOnlyOnExistingEntries(t *testing.T) {
	e := newEnv(t, "")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	open := ln.Addr().(*net.TCPAddr).Port
	entry, err := e.st.SaveEntry(context.Background(), store.Entry{Name: "srv-lab-01", Kind: store.KindSSH, Host: "127.0.0.1", Port: open,
		Settings: json.RawMessage(`{"mac":"02-00-5e-10-20-ab","wolBroadcast":"203.0.113.255"}`)})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/entries/" + entry.ID

	var ports struct {
		Address string
		Results []portResult
	}
	if code := e.do("POST", path+"/tools/ports", map[string]any{"ports": []int{open, 1, open}}, &ports); code != 200 || ports.Address != "127.0.0.1" || len(ports.Results) != 2 {
		t.Fatalf("ports : %d %+v", code, ports)
	}
	if ports.Results[0].Status != "refused" || ports.Results[1].Port != open || ports.Results[1].Status != "reachable" {
		t.Fatalf("états : %+v", ports.Results)
	}
	many := make([]int, 101)
	for i := range many {
		many[i] = i + 1
	}
	for _, bad := range []any{map[string]any{"ports": []int{}}, map[string]any{"ports": []int{0}}, map[string]any{"ports": []int{70000}}, map[string]any{"ports": many},
		map[string]any{"ports": []int{22}, "host": "203.0.113.1"}} {
		if code := e.do("POST", path+"/tools/ports", bad, nil); code != http.StatusBadRequest {
			t.Errorf("%v accepté : %d", bad, code)
		}
	}
	var dns struct{ Answers []dnsAnswer }
	if code := e.do("POST", path+"/tools/dns", nil, &dns); code != 200 || len(dns.Answers) != 1 || dns.Answers[0].Address != "127.0.0.1" {
		t.Fatalf("dns : %d %+v", code, dns)
	}
	for _, tool := range []string{"/tools/dns", "/tools/ports", "/wake"} {
		if code := e.do("POST", "/api/entries/inconnue"+tool, map[string]any{"ports": []int{22}}, nil); code != http.StatusNotFound {
			t.Errorf("%s sans entrée : %d", tool, code)
		}
	}

	previous := sendWake
	defer func() { sendWake = previous }()
	var sent store.Wake
	var failure error
	sendWake = func(_ context.Context, w store.Wake, _ string) error { sent = w; return failure }
	if code := e.do("POST", path+"/wake", nil, nil); code != 200 || sent.Broadcast.String() != "203.0.113.255" {
		t.Fatalf("réveil : %d %+v", code, sent)
	}
	if p := magicPacket(sent.MAC); len(p) != 102 || !bytes.Equal(p[:6], bytes.Repeat([]byte{0xff}, 6)) || !bytes.Equal(p[96:], sent.MAC) {
		t.Fatalf("paquet magique : %x", p)
	}
	failure = errors.New("réseau coupé")
	if code := e.do("POST", path+"/wake", nil, nil); code != http.StatusBadGateway {
		t.Fatalf("échec d'envoi : %d", code)
	}
	web, _ := e.st.SaveEntry(context.Background(), store.Entry{Name: "web", Kind: store.KindWeb, URL: "https://[2001:db8::1]:8443/x"})
	if entryHost(web) != "2001:db8::1" {
		t.Fatalf("hôte web : %q", entryHost(web))
	}
	if code := e.do("POST", "/api/entries/"+web.ID+"/wake", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("réveil sans adresse MAC : %d", code)
	}

	var events []store.AuditEvent
	e.do("GET", "/api/audit", nil, &events)
	seen := map[string]string{}
	for _, ev := range events {
		seen[ev.Action] += ev.Target + " " + ev.Detail + "\n"
	}
	if !strings.Contains(seen["tools.ports"], "srv-lab-01 127.0.0.1 · 2 port(s) : 1, ") || seen["tools.dns"] == "" || strings.Count(seen["entry.wake"], "02:00:5E:10:20:AB") != 1 {
		t.Fatalf("journal : %v", seen)
	}
}
