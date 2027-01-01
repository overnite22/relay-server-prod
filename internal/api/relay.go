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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/overnite22/relay-public/internal/auth"
	"github.com/overnite22/relay-public/internal/store"
)

// Passage par le serveur : Relay Desktop, hors du réseau local, joint l'hôte
// d'une entrée à travers ce WebSocket (octets TCP bruts). Seuls l'hôte et le
// port de l'entrée sont accessibles : ce n'est ni un proxy ouvert ni un VPN.
//
// Connexion rapide (GET /relay) : même passage vers une adresse saisie à la
// main. Un utilisateur autorisé peut déjà créer une entrée pour n'importe
// quelle adresse : ce n'est pas un droit de plus. RELAY_QUICK_RELAY=off la coupe.

const (
	relayDialTime = 6 * time.Second
	relayPing     = 15 * time.Second // sous le délai d'inactivité des proxys (60 s nginx, 100 s Cloudflare)
	relayMisses   = 3
	relayPerUser  = 128
	relayTotal    = 512
	relayFrame    = 32 << 10
	relayGrace    = 30 * time.Second // une page web ouvre et ferme beaucoup de connexions
)

var errRelayForbidden = errors.New("adresse réservée au serveur")

func (s *Server) relayRoutes(r chi.Router) {
	r.Get("/entries/{id}/relay", s.relayEntry)
	r.Get("/relay", s.relayQuick)
}

// relayPorts : ports joignables pour une entrée, le premier par défaut.
func relayPorts(e store.Entry) []int {
	switch e.Kind {
	case store.KindSSH, store.KindRDP, store.KindVNC:
		return []int{e.Port}
	case store.KindWeb:
		u, err := url.Parse(e.URL)
		if err != nil {
			return nil
		}
		main := 443
		if u.Scheme == "http" {
			main = 80
		}
		if p, err := strconv.Atoi(u.Port()); err == nil {
			main = p
		}
		// Redirections habituelles http → https sur le même hôte.
		return []int{main, 80, 443}
	}
	return nil
}

// relayDenied refuse les services internes du serveur : boucle locale,
// métadonnées, guacd (sans authentification) et Relay lui-même (en-têtes de
// confiance d'un proxy).
func (s *Server) relayDenied(ip netip.Addr, port uint16) bool {
	ip = ip.Unmap()
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return true
	}
	if ip.IsLoopback() {
		return !s.relayLoopback
	}
	if _, p, err := net.SplitHostPort(s.opt.GuacdAddr); err == nil && p == strconv.Itoa(int(port)) && s.guacdIPs()[ip.String()] {
		return true
	}
	if s.opt.ListenPort == int(port) {
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(net.IP(ip.AsSlice())) {
				return true
			}
		}
	}
	return false
}

// relayDial contrôle l'adresse réellement jointe, après résolution du nom.
func (s *Server) relayDial(ctx context.Context, host string, port int) (net.Conn, error) {
	d := net.Dialer{Timeout: relayDialTime, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || s.relayDenied(ap.Addr().WithZone(""), ap.Port()) {
			return errRelayForbidden
		}
		return nil
	}}
	return d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
}

type relayUsage struct {
	mu     sync.Mutex
	total  int
	byUser map[string]int
	groups map[string]*relayGroup
	links  map[string]*relayLink
}

// relayGroup réunit les connexions d'un appareil vers une même entrée : une
// ligne d'ouverture et une de fermeture au journal, pas une par connexion.
type relayGroup struct {
	active int
	bytes  atomic.Int64
	start  time.Time
	last   time.Time
	timer  *time.Timer
}

func (u *relayUsage) take(user string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.total >= relayTotal || u.byUser[user] >= relayPerUser {
		return false
	}
	if u.byUser == nil {
		u.byUser = map[string]int{}
	}
	u.total++
	u.byUser[user]++
	return true
}

func (u *relayUsage) release(user string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.total--
	if u.byUser[user]--; u.byUser[user] <= 0 {
		delete(u.byUser, user)
	}
}

func (s *Server) relayOpened(key, user, name, address string) *relayGroup {
	u := &s.relays
	u.mu.Lock()
	defer u.mu.Unlock()
	if g := u.groups[key]; g != nil {
		g.active++
		if g.timer != nil {
			g.timer.Stop()
			g.timer = nil
		}
		return g
	}
	if u.groups == nil {
		u.groups = map[string]*relayGroup{}
	}
	g := &relayGroup{active: 1, start: time.Now()}
	u.groups[key] = g
	_ = s.opt.Store.Audit(context.Background(), user, "relay.open", name, address)
	return g
}

func (s *Server) relayClosed(key, user, name string, g *relayGroup, grace time.Duration) {
	u := &s.relays
	u.mu.Lock()
	defer u.mu.Unlock()
	g.active--
	g.last = time.Now()
	if g.active > 0 {
		return
	}
	end := func() {
		delete(u.groups, key)
		detail := fmt.Sprintf("durée %s · %s", g.last.Sub(g.start).Round(time.Second), humanBytes(g.bytes.Load()))
		_ = s.opt.Store.Audit(context.Background(), user, "relay.close", name, detail)
	}
	if grace == 0 {
		end()
		return
	}
	var t *time.Timer
	t = time.AfterFunc(grace, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if g.active == 0 && g.timer == t {
			end()
		}
	})
	g.timer = t
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f Gio", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f Mio", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%d Kio", (n+1023)/1024)
	}
}

// relayGoal : machine demandée par l'appareil.
type relayGoal struct {
	id, name, host string
	port           int
	grace          time.Duration
}

func (s *Server) relayEntry(w http.ResponseWriter, r *http.Request) {
	if !relayAllowed(w, r) {
		return
	}
	e, host, ok := s.toolTarget(w, r)
	if !ok {
		return
	}
	ports := relayPorts(e)
	if len(ports) == 0 {
		s.fail(w, r, store.ErrInvalid{Msg: "ce type d'entrée ne passe pas par le serveur"})
		return
	}
	port := ports[0]
	if q := r.URL.Query().Get("port"); q != "" {
		p, err := strconv.Atoi(q)
		if err != nil || !slices.Contains(ports, p) {
			writeErr(w, http.StatusForbidden, "port non prévu par cette entrée")
			return
		}
		port = p
	}
	g := relayGoal{id: e.ID, name: e.Name, host: host, port: port}
	if e.Kind == store.KindWeb {
		g.grace = relayGrace
	}
	s.relayTCP(w, r, g)
}

func (s *Server) relayQuick(w http.ResponseWriter, r *http.Request) {
	if !relayAllowed(w, r) {
		return
	}
	if s.opt.NoQuickRelay {
		writeErr(w, http.StatusForbidden, "connexion rapide par le serveur désactivée")
		return
	}
	q := r.URL.Query()
	host := strings.TrimSuffix(strings.TrimPrefix(q.Get("host"), "["), "]")
	port, err := strconv.Atoi(q.Get("port"))
	if err != nil || port < 1 || port > 65535 || host == "" || len(host) > 253 ||
		strings.ContainsFunc(host, func(c rune) bool { return c <= ' ' || c > '~' || strings.ContainsRune("/\\?#@[]", c) }) {
		s.fail(w, r, store.ErrInvalid{Msg: "hôte ou port invalide"})
		return
	}
	g := relayGoal{id: "quick|" + net.JoinHostPort(host, strconv.Itoa(port)), name: "connexion rapide", host: host, port: port}
	if q.Get("kind") == store.KindWeb {
		g.grace = relayGrace
	}
	s.relayTCP(w, r, g)
}

func relayAllowed(w http.ResponseWriter, r *http.Request) bool {
	if auth.Method(r.Context()) != auth.MethodToken {
		writeErr(w, http.StatusForbidden, "le passage par le serveur est réservé aux appareils appairés")
		return false
	}
	return true
}

func (s *Server) relayTCP(w http.ResponseWriter, r *http.Request, goal relayGoal) {
	ctx := r.Context()
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.fail(w, r, store.ErrInvalid{Msg: "WebSocket attendu"})
		return
	}
	// Une connexion n'appartient qu'à l'appareil et à la machine d'origine.
	key := fmt.Sprintf("%x|%s", hashToken(r.Header.Get("Authorization")), goal.id)
	if q := r.URL.Query(); q.Has("resume") {
		s.relayResume(w, r, key, q.Get("resume"), q.Get("received"))
		return
	}
	user := auth.User(ctx)
	if !s.relays.take(user) && !(s.relays.evict(user) && s.relays.take(user)) {
		writeErr(w, http.StatusTooManyRequests, "trop de connexions par le serveur")
		return
	}
	conn, err := s.relayDial(ctx, goal.host, goal.port)
	if err != nil {
		s.relays.release(user)
		if errors.Is(err, errRelayForbidden) {
			writeErr(w, http.StatusForbidden, "adresse interdite : "+errRelayForbidden.Error())
			return
		}
		// 424 : une erreur 502 serait remplacée par la page d'un proxy.
		status := connectionStatus(err)
		w.Header().Set("X-Relay-Status", status)
		writeJSON(w, http.StatusFailedDependency, map[string]string{"error": "le serveur ne joint pas cette machine", "status": status})
		return
	}
	ws, err := relayAccept(w, r)
	if err != nil {
		conn.Close()
		s.relays.release(user)
		return
	}
	group := s.relayOpened(key, user, goal.name, net.JoinHostPort(goal.host, strconv.Itoa(goal.port)))
	l := newRelayLink(conn, key, user, &group.bytes)
	l.ended = func() {
		s.relays.forget(l)
		s.relays.release(user)
		s.relayClosed(key, user, goal.name, group, goal.grace)
	}
	s.relays.remember(l)
	go l.read()
	s.relayServe(r, l, ws, 0)
}

func relayAccept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{relayV2, relayV1}})
	if err == nil {
		ws.SetReadLimit(4 << 20)
	}
	return ws, err
}
