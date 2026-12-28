package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/overnite22/relay-public/internal/store"
)

// Outils réseau lancés depuis le serveur, sur l'hôte d'une entrée existante
// uniquement : aucune adresse libre, pour ne pas faire du serveur un scanner.
// Chaque usage est journalisé.

const (
	maxToolPorts   = 100
	toolWorkers    = 8
	toolPortTime   = 2 * time.Second
	toolDNSTime    = 5 * time.Second
	maxToolRequest = 4 // tests de ports simultanés, tous utilisateurs confondus
	wolPort        = 9
)

var portTests = make(chan struct{}, maxToolRequest)

func (s *Server) toolRoutes(r chi.Router) {
	r.Post("/entries/{id}/tools/dns", s.toolDNS)
	r.Post("/entries/{id}/tools/ports", s.toolPorts)
	r.Post("/entries/{id}/wake", s.wakeEntry)
}

// entryHost renvoie l'hôte d'une entrée (celui de l'URL pour une entrée web).
func entryHost(e store.Entry) string {
	host := e.Host
	if e.Kind == store.KindWeb {
		if u, err := url.Parse(e.URL); err == nil {
			host = u.Hostname()
		}
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]")
}

// toolTarget lit l'entrée de la requête ; en cas d'échec, la réponse est écrite.
func (s *Server) toolTarget(w http.ResponseWriter, r *http.Request) (store.Entry, string, bool) {
	e, err := s.opt.Store.GetEntry(r.Context(), chi.URLParam(r, "id"))
	if err == nil && entryHost(e) == "" {
		err = store.ErrInvalid{Msg: "cette entrée n'a pas d'hôte"}
	}
	if err != nil {
		s.fail(w, r, err)
		return e, "", false
	}
	return e, entryHost(e), true
}

func resolveHost(ctx context.Context, host string) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, toolDNSTime)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return nil, store.ErrInvalid{Msg: "nom introuvable depuis le serveur : " + host}
		}
		return nil, store.ErrInvalid{Msg: "résolution DNS impossible depuis le serveur : " + host}
	}
	for i := range ips {
		ips[i] = ips[i].Unmap()
	}
	slices.SortStableFunc(ips, func(a, b netip.Addr) int { return b2i(a.Is6()) - b2i(b.Is6()) })
	return slices.Compact(ips), nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

type dnsAnswer struct {
	Address string   `json:"address"`
	Names   []string `json:"names"`
}

func (s *Server) toolDNS(w http.ResponseWriter, r *http.Request) {
	e, host, ok := s.toolTarget(w, r)
	if !ok {
		return
	}
	s.audit(r, "tools.dns", e.Name, host)
	ips, err := resolveHost(r.Context(), host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answers := make([]dnsAnswer, min(len(ips), 16))
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(r.Context(), toolDNSTime)
			defer cancel()
			names, _ := net.DefaultResolver.LookupAddr(ctx, ips[i].String())
			for j, n := range names {
				names[j] = strings.TrimSuffix(n, ".")
			}
			answers[i] = dnsAnswer{Address: ips[i].String(), Names: append([]string{}, names...)}
		})
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"host": host, "answers": answers})
}

type portResult struct {
	Port       int    `json:"port"`
	Status     string `json:"status"` // comme test-connection : reachable, refused, timeout…
	DurationMs int64  `json:"durationMs"`
}

func (s *Server) toolPorts(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ports []int `json:"ports"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	slices.Sort(in.Ports)
	in.Ports = slices.Compact(in.Ports)
	if len(in.Ports) == 0 || len(in.Ports) > maxToolPorts {
		s.fail(w, r, store.ErrInvalid{Msg: fmt.Sprintf("indiquez de 1 à %d ports", maxToolPorts)})
		return
	}
	if in.Ports[0] < 1 || in.Ports[len(in.Ports)-1] > 65535 {
		s.fail(w, r, store.ErrInvalid{Msg: "port invalide (1 à 65535)"})
		return
	}
	e, host, ok := s.toolTarget(w, r)
	if !ok {
		return
	}
	select {
	case portTests <- struct{}{}:
		defer func() { <-portTests }()
	default:
		writeErr(w, http.StatusTooManyRequests, "trop de tests en cours, réessayez dans quelques secondes")
		return
	}
	s.audit(r, "tools.ports", e.Name, fmt.Sprintf("%s · %d port(s) : %s", host, len(in.Ports), portList(in.Ports)))
	ips, err := resolveHost(r.Context(), host)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	results := make([]portResult, len(in.Ports))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(toolWorkers, len(in.Ports)) {
		wg.Go(func() {
			for i := range jobs {
				res := checkTCP(r.Context(), netip.AddrPortFrom(ips[0], uint16(in.Ports[i])).String(), toolPortTime)
				results[i] = portResult{Port: in.Ports[i], Status: res.Status, DurationMs: res.DurationMs}
			}
		})
	}
	for i := range in.Ports {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"host": host, "address": ips[0].String(), "results": results})
}

// portList résume les ports testés pour le journal.
func portList(ports []int) string {
	parts := []string{}
	for i, p := range ports {
		if i == 20 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, fmt.Sprint(p))
	}
	return strings.Join(parts, ", ")
}

func magicPacket(mac net.HardwareAddr) []byte {
	return append(slices.Repeat([]byte{0xff}, 6), slices.Repeat([]byte(mac), 16)...)
}

// sendWake envoie le paquet à la diffusion et, en complément, à l'hôte lui-même
// (dernière adresse connue du routeur) ; variable remplacée dans les tests.
var sendWake = func(ctx context.Context, w store.Wake, host string) error {
	target := netip.AddrFrom4([4]byte{255, 255, 255, 255})
	if w.Broadcast.IsValid() {
		target = w.Broadcast
	}
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return err
	}
	defer conn.Close()
	packet := magicPacket(w.MAC)
	send := func(ip netip.Addr) error {
		_, err := conn.WriteTo(packet, net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, wolPort)))
		return err
	}
	if err := send(target); err != nil {
		return err
	}
	if ips, err := resolveHost(ctx, host); err == nil && ips[0].Is4() {
		_ = send(ips[0])
	}
	return nil
}

func (s *Server) wakeEntry(w http.ResponseWriter, r *http.Request) {
	e, host, ok := s.toolTarget(w, r)
	if !ok {
		return
	}
	wake, ok := store.WakeSettings(e)
	if !ok {
		s.fail(w, r, store.ErrInvalid{Msg: "indiquez l'adresse MAC dans l'entrée (section Réseau)"})
		return
	}
	if err := sendWake(r.Context(), wake, host); err != nil {
		s.log.Warn("Wake-on-LAN", "entry", e.Name, "err", err)
		writeErr(w, http.StatusBadGateway, "envoi du paquet de réveil impossible depuis le serveur")
		return
	}
	mac := strings.ToUpper(wake.MAC.String())
	s.audit(r, "entry.wake", e.Name, mac)
	writeJSON(w, http.StatusOK, map[string]string{"mac": mac})
}
