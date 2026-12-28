package imports

import (
	"errors"
	"strconv"
	"strings"

	"github.com/overnite22/relay-public/internal/rdmimport"
	"github.com/overnite22/relay-public/internal/store"
)

const puttySessions = `\software\simontatham\putty\sessions\`

// unescapePuTTY décode les noms de session PuTTY (%20, %5C...).
func unescapePuTTY(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// regString décode une valeur chaîne .reg ("..." avec \\ et \").
func regString(s string) (string, bool) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", false
	}
	s = s[1 : len(s)-1]
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String(), true
}

// parsePuTTY lit un export du registre (.reg) de
// HKCU\Software\SimonTatham\PuTTY\Sessions.
func parsePuTTY(data []byte) (rdmimport.Plan, error) {
	var p rdmimport.Plan
	src := strings.ReplaceAll(text(data), "\r\n", "\n")
	if !strings.HasPrefix(strings.TrimSpace(src), "Windows Registry Editor") && !strings.HasPrefix(strings.TrimSpace(src), "REGEDIT4") {
		return p, errors.New("ce fichier n'est pas un export du registre Windows (.reg)")
	}
	type session struct {
		name   string
		values map[string]string
	}
	var sessions []*session
	var cur *session
	var pending string
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if pending != "" {
			line, pending = pending+line, ""
		}
		if strings.HasSuffix(line, `\`) && !strings.HasPrefix(line, "[") {
			pending = strings.TrimSuffix(line, `\`)
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			key := line[1 : len(line)-1]
			cur = nil
			low := strings.ToLower(key)
			if i := strings.Index(low, puttySessions); i >= 0 && !strings.HasPrefix(key, "-") {
				name := key[i+len(puttySessions):]
				if name != "" && !strings.Contains(name, `\`) {
					cur = &session{name: unescapePuTTY(name), values: map[string]string{}}
					sessions = append(sessions, cur)
				}
			}
			continue
		}
		if cur == nil || !strings.HasPrefix(line, `"`) {
			continue
		}
		eq := strings.Index(line, `"=`)
		if eq < 0 {
			continue
		}
		k, ok := regString(line[:eq+1])
		if !ok {
			continue
		}
		v := line[eq+2:]
		if s, ok := regString(v); ok {
			cur.values[strings.ToLower(k)] = s
		} else if strings.HasPrefix(strings.ToLower(v), "dword:") {
			if n, err := strconv.ParseUint(v[6:], 16, 32); err == nil {
				cur.values[strings.ToLower(k)] = strconv.FormatUint(n, 10)
			}
		}
	}
	if len(sessions) == 0 {
		return p, errors.New("aucune session PuTTY trouvée (clé HKEY_CURRENT_USER\\Software\\SimonTatham\\PuTTY\\Sessions attendue)")
	}
	for _, s := range sessions {
		v := s.values
		host := strings.TrimSpace(v["hostname"])
		if s.name == "Default Settings" && host == "" {
			continue
		}
		proto := firstNonEmpty(v["protocol"], "ssh")
		if !strings.EqualFold(proto, "ssh") {
			p.Skipped = append(p.Skipped, rdmimport.Skipped{Name: s.name, Type: proto, Reason: "protocole non pris en charge"})
			continue
		}
		if host == "" {
			p.Skipped = append(p.Skipped, rdmimport.Skipped{Name: s.name, Type: proto, Reason: "hôte absent"})
			continue
		}
		user := strings.TrimSpace(v["username"])
		if at := strings.LastIndex(host, "@"); at > 0 {
			if user == "" {
				user = host[:at]
			}
			host = host[at+1:]
		}
		port, _ := strconv.Atoi(v["portnumber"])
		e := rdmimport.Entry{Name: s.name, Kind: store.KindSSH, Host: host, Port: defaultPort(store.KindSSH, port), Username: user, RDMType: "PuTTY"}
		var notes []string
		if k := strings.TrimSpace(v["publickeyfile"]); k != "" {
			notes = append(notes, "Clé privée PuTTY référencée (non importée) : "+k)
		}
		if c := strings.TrimSpace(v["detachedcertificate"]); c != "" {
			notes = append(notes, "Certificat SSH référencé (non importé) : "+c)
		}
		e.Notes = strings.Join(notes, "\n")
		p.Entries = append(p.Entries, e)
	}
	if n := len(p.Entries); n > 0 {
		for _, e := range p.Entries {
			if e.Notes != "" {
				p.Warnings = append(p.Warnings, "Des sessions référencent une clé privée (.ppk) : importez-la dans le coffre puis liez-la (voir les notes des entrées).")
				break
			}
		}
	}
	return p, nil
}
