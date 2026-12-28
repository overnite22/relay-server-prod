package store

import (
	"encoding/json"
	"net"
	"net/netip"
	"regexp"
	"strings"
)

// Wake-on-LAN : adresse MAC d'une entrée (settings.mac), adresse de diffusion
// facultative (wolBroadcast) et réveil avant l'ouverture (wakeBeforeOpen).
// Mêmes clés et mêmes règles que Relay Desktop (core/src/wake.rs).

var macRe = regexp.MustCompile(`^(?:[0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){5}|[0-9A-Fa-f]{2}(?:-[0-9A-Fa-f]{2}){5}|[0-9A-Fa-f]{4}(?:\.[0-9A-Fa-f]{4}){2}|[0-9A-Fa-f]{12})$`)

// ParseMAC accepte AA:BB:CC:DD:EE:FF, AA-BB-…, AABB.CCDD.EEFF et AABBCCDDEEFF ;
// les adresses nulles et de groupe (jamais celles d'une carte) sont refusées.
func ParseMAC(s string) (net.HardwareAddr, bool) {
	s = strings.TrimSpace(s)
	if !macRe.MatchString(s) {
		return nil, false
	}
	hex := strings.NewReplacer(":", "", "-", "", ".", "").Replace(s)
	mac, err := net.ParseMAC(hex[:4] + "." + hex[4:8] + "." + hex[8:])
	if err != nil || mac[0]&1 == 1 || mac.String() == "00:00:00:00:00:00" {
		return nil, false
	}
	return mac, true
}

// ParseBroadcast accepte une IPv4 de diffusion ou d'hôte (ni boucle locale, ni multicast).
func ParseBroadcast(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(s))
	return ip, err == nil && ip.Is4() && !ip.IsUnspecified() && !ip.IsLoopback() && !ip.IsMulticast()
}

// Wake regroupe les réglages Wake-on-LAN d'une entrée.
type Wake struct {
	MAC       net.HardwareAddr
	Broadcast netip.Addr // invalide : diffusion limitée
}

// WakeSettings lit les réglages Wake-on-LAN d'une entrée ; ok est faux sans adresse MAC.
func WakeSettings(e Entry) (w Wake, ok bool) {
	var s struct {
		MAC       string `json:"mac"`
		Broadcast string `json:"wolBroadcast"`
	}
	if json.Unmarshal(e.Settings, &s) != nil {
		return w, false
	}
	if ip, valid := ParseBroadcast(s.Broadcast); valid {
		w.Broadcast = ip
	}
	w.MAC, ok = ParseMAC(s.MAC)
	return w, ok
}

// normalizeWake vérifie et normalise les clés Wake-on-LAN (vides : retirées).
// Sans aucune de ces clés, raw est renvoyé inchangé.
func normalizeWake(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return raw, ErrInvalid{"paramètres avancés invalides (objet JSON attendu)"}
	}
	mac, hasMAC := m["mac"]
	broadcast, hasBroadcast := m["wolBroadcast"]
	before, hasBefore := m["wakeBeforeOpen"]
	if !hasMAC && !hasBroadcast && !hasBefore {
		return raw, nil
	}
	if hasMAC {
		var s string
		if json.Unmarshal(mac, &s) != nil {
			return raw, ErrInvalid{"adresse MAC invalide (AA:BB:CC:DD:EE:FF attendu)"}
		}
		if strings.TrimSpace(s) != "" {
			hw, ok := ParseMAC(s)
			if !ok {
				return raw, ErrInvalid{"adresse MAC invalide (AA:BB:CC:DD:EE:FF attendu)"}
			}
			s = strings.ToUpper(hw.String())
		}
		if err := setOrDelete(m, "mac", s, strings.TrimSpace(s) == ""); err != nil {
			return raw, err
		}
	}
	if hasBroadcast {
		var s string
		if json.Unmarshal(broadcast, &s) != nil {
			return raw, ErrInvalid{"adresse de diffusion invalide (IPv4 attendue, par ex. 203.0.113.255)"}
		}
		if s = strings.TrimSpace(s); s != "" {
			if _, ok := ParseBroadcast(s); !ok {
				return raw, ErrInvalid{"adresse de diffusion invalide (IPv4 attendue, par ex. 203.0.113.255)"}
			}
		}
		if err := setOrDelete(m, "wolBroadcast", s, s == ""); err != nil {
			return raw, err
		}
	}
	if hasBefore {
		var on bool
		if json.Unmarshal(before, &on) != nil {
			return raw, ErrInvalid{"wakeBeforeOpen doit être un booléen"}
		}
		if _, ok := m["mac"]; on && !ok {
			return raw, ErrInvalid{"réveil avant l'ouverture : indiquez l'adresse MAC"}
		}
		if err := setOrDelete(m, "wakeBeforeOpen", on, !on); err != nil {
			return raw, err
		}
	}
	return json.Marshal(m)
}
