package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseMAC(t *testing.T) {
	for _, s := range []string{"02:00:5e:10:20:ab", "02-00-5E-10-20-AB", "0200.5e10.20ab", " 02005E1020AB "} {
		mac, ok := ParseMAC(s)
		if !ok || strings.ToUpper(mac.String()) != "02:00:5E:10:20:AB" {
			t.Errorf("%q : %v %v", s, mac, ok)
		}
	}
	for _, s := range []string{"", "02:00:5e:10:20", "02:00:5e:10:20:zz", "02:00-5e:10:20:ab", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01", "02:00:5e:10:20:ab:cd:ef"} {
		if _, ok := ParseMAC(s); ok {
			t.Errorf("%q accepté", s)
		}
	}
}

func TestNormalizeWake(t *testing.T) {
	out, err := normalizeWake(json.RawMessage(`{"mac":" 02-00-5e-10-20-ab ","wolBroadcast":"203.0.113.255","wakeBeforeOpen":true,"other":{"k":1}}`))
	if err != nil || string(out) != `{"mac":"02:00:5E:10:20:AB","other":{"k":1},"wakeBeforeOpen":true,"wolBroadcast":"203.0.113.255"}` {
		t.Fatalf("%s %v", out, err)
	}
	w, ok := WakeSettings(Entry{Settings: out})
	if !ok || w.Broadcast.String() != "203.0.113.255" {
		t.Fatalf("%+v %v", w, ok)
	}
	if out, err = normalizeWake(json.RawMessage(`{"mac":"","wolBroadcast":" ","wakeBeforeOpen":false}`)); err != nil || string(out) != `{}` {
		t.Fatalf("clés vides : %s %v", out, err)
	}
	if out, _ = normalizeWake(json.RawMessage(`{ "sftp": false }`)); string(out) != `{ "sftp": false }` {
		t.Fatalf("settings modifiés sans raison : %s", out)
	}
	for _, bad := range []string{`{"mac":"x"}`, `{"mac":7}`, `{"wolBroadcast":"127.0.0.1"}`, `{"wolBroadcast":"srv-lab-01"}`, `{"wakeBeforeOpen":"oui"}`, `{"wakeBeforeOpen":true}`} {
		if _, err := normalizeWake(json.RawMessage(bad)); err == nil {
			t.Errorf("%s accepté", bad)
		}
	}
}
