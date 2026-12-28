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

const (
	relayDialTime = 6 * time.Second
	relayPing     = 25 * time.Second // sous le délai d'inactivité des proxys (60 s nginx, 100 s Cloudflare)
	relayMisses   = 3
	relayPerUser  = 128
	relayTotal    = 512
	relayFrame    = 32 << 10
	relayGrace    = 30 * time.Second // une page web ouvre et ferme beaucoup de connexions
)

var errRelayForbidden = errors.New("adresse réservée au serveur")

func (s *Server) relayRoutes(r chi.Router) {
	r.Get("/entries/{id}/relay", s.relayTCP)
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

func (s *Server) relayTCP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if auth.Method(ctx) != auth.MethodToken {
		writeErr(w, http.StatusForbidden, "le passage par le serveur est réservé aux appareils appairés")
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
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.fail(w, r, store.ErrInvalid{Msg: "WebSocket attendu"})
		return
	}
	user := auth.User(ctx)
	if !s.relays.take(user) {
		writeErr(w, http.StatusTooManyRequests, "trop de connexions par le serveur")
		return
	}
	defer s.relays.release(user)

	conn, err := s.relayDial(ctx, host, port)
	if err != nil {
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
	defer conn.Close()
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"relay-tcp"}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(4 << 20)

	address := net.JoinHostPort(host, strconv.Itoa(port))
	key := fmt.Sprintf("%x|%s", hashToken(r.Header.Get("Authorization")), e.ID)
	var grace time.Duration
	if e.Kind == store.KindWeb {
		grace = relayGrace
	}
	group := s.relayOpened(key, user, e.Name, address)
	defer s.relayClosed(key, user, e.Name, group, grace)
	s.relayPump(ctx, ws, conn, &group.bytes, func() bool {
		_, _, err := s.opt.Auth.Resolve(r)
		return !errors.Is(err, auth.ErrUnauthenticated) && !errors.Is(err, auth.ErrForbidden)
	})
}

// relayPump recopie les octets dans les deux sens jusqu'à la fin d'un côté.
// `allowed` est revérifié régulièrement : révoquer un appareil coupe ses
// connexions en cours.
func (s *Server) relayPump(ctx context.Context, ws *websocket.Conn, conn net.Conn, bytes *atomic.Int64, allowed func() bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	go func() {
		defer cancel()
		tick := time.NewTicker(s.relayPing())
		defer tick.Stop()
		misses, seen := 0, int64(0)
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if !allowed() {
				ws.Close(websocket.StatusPolicyViolation, "appareil révoqué")
				return
			}
			pctx, done := context.WithTimeout(ctx, s.relayPing())
			err := ws.Ping(pctx)
			done()
			// Un transfert qui avance vaut une réponse au ping.
			if n := bytes.Load(); err == nil || n != seen {
				misses, seen = 0, n
			} else if misses++; misses >= relayMisses {
				return
			}
		}
	}()
	go func() {
		defer cancel()
		buf := make([]byte, relayFrame)
		for {
			typ, rd, err := ws.Reader(ctx)
			if err != nil || typ != websocket.MessageBinary {
				return
			}
			for {
				n, err := rd.Read(buf)
				if n > 0 {
					bytes.Add(int64(n))
					if _, werr := conn.Write(buf[:n]); werr != nil {
						return
					}
				}
				if err != nil {
					break
				}
			}
		}
	}()
	buf := make([]byte, relayFrame)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			bytes.Add(int64(n))
			if werr := ws.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				ws.Close(websocket.StatusNormalClosure, "")
			}
			return
		}
	}
}

func (s *Server) relayPing() time.Duration {
	if s.pingEvery > 0 {
		return s.pingEvery
	}
	return relayPing
}
