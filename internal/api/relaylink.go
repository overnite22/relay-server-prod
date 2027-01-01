package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/overnite22/relay-public/internal/auth"
)

// Protocole relay-tcp.2 : le WebSocket peut se couper (changement de réseau,
// proxy redémarré) sans fermer la connexion vers la machine. Chaque côté garde
// les octets que l'autre n'a pas confirmés et les renvoie à la reprise.
//
//   - trames binaires : octets de la session ;
//   - premier texte du serveur : relayHello ;
//   - textes suivants, dans les deux sens : « a<n> », n octets reçus en tout ;
//   - reprise : même adresse, avec ?resume=<id>&received=<n> ;
//   - fermeture 1000 : fin voulue. Toute autre coupure peut être reprise.
//
// relay-tcp (Relay Desktop 0.4.0) n'a que les trames binaires.
const (
	relayV1 = "relay-tcp"
	relayV2 = "relay-tcp.2"

	relayWindow   = 1 << 20 // octets gardés par connexion en attendant la confirmation
	relayAckBytes = 64 << 10
	relayAckTime  = 300 * time.Millisecond
	relayHold     = 2 * time.Minute // attente d'une reprise
)

type relayHello struct {
	ID       string `json:"id"`
	Received int64  `json:"received"`
	Hold     int    `json:"hold"` // secondes
	Ping     int    `json:"ping"` // secondes
}

// relayLink : connexion vers une machine, reliée à un WebSocket à la fois.
type relayLink struct {
	id, key, user string
	conn          net.Conn
	ended         func()
	bytes         *atomic.Int64
	wake          chan struct{} // des octets, une confirmation ou la fin à envoyer
	room          chan struct{} // de la place dans buf
	stop          chan struct{} // connexion terminée

	mu       sync.Mutex
	buf      []byte // octets de la machine à partir de base, non confirmés
	base     int64
	eof      bool
	received int64 // octets remis à la machine
	closed   bool
	cut      context.CancelFunc // coupe le WebSocket en cours
	free     chan struct{}      // fermé quand le WebSocket en cours est lâché
	timer    *time.Timer
}

func newRelayLink(conn net.Conn, key, user string, bytes *atomic.Int64) *relayLink {
	return &relayLink{id: rand.Text(), key: key, user: user, conn: conn, bytes: bytes,
		wake: make(chan struct{}, 1), room: make(chan struct{}, 1), stop: make(chan struct{})}
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// read met de côté ce que la machine envoie, dans la limite de relayWindow.
func (l *relayLink) read() {
	chunk := make([]byte, relayFrame)
	for {
		n, err := l.conn.Read(chunk)
		l.bytes.Add(int64(n))
		l.mu.Lock()
		l.buf = append(l.buf, chunk[:n]...)
		l.eof = err != nil
		full := len(l.buf) >= relayWindow
		l.mu.Unlock()
		signal(l.wake)
		if err != nil {
			return
		}
		for full {
			select {
			case <-l.room:
			case <-l.stop:
				return
			}
			l.mu.Lock()
			full = len(l.buf) >= relayWindow
			l.mu.Unlock()
		}
	}
}

// confirm oublie les octets reçus par l'appareil, jusqu'à n.
func (l *relayLink) confirm(n int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n < l.base || n > l.base+int64(len(l.buf)) {
		return false
	}
	// Les tranches en cours d'envoi restent valides : rien n'est réécrit.
	l.buf, l.base = l.buf[n-l.base:], n
	if len(l.buf) == 0 {
		l.buf = nil
	}
	signal(l.room)
	signal(l.wake)
	return true
}

func (l *relayLink) close() {
	l.mu.Lock()
	done := l.closed
	l.closed = true
	if l.timer != nil {
		l.timer.Stop()
	}
	l.mu.Unlock()
	if done {
		return
	}
	close(l.stop)
	l.conn.Close()
	l.ended()
}

// attach réserve la connexion à un nouveau WebSocket et coupe le précédent,
// souvent mort sans que le serveur le sache encore.
func (l *relayLink) attach(ctx context.Context) (context.Context, int) {
	deadline := time.After(5 * time.Second)
	for {
		l.mu.Lock()
		if l.closed {
			l.mu.Unlock()
			return nil, http.StatusGone
		}
		if l.free == nil {
			ctx, cancel := context.WithCancel(ctx)
			l.cut, l.free = cancel, make(chan struct{})
			if l.timer != nil {
				l.timer.Stop()
				l.timer = nil
			}
			l.mu.Unlock()
			return ctx, 0
		}
		free := l.free
		l.cut()
		l.mu.Unlock()
		select {
		case <-free:
		case <-deadline:
			// Machine lente à lire : l'appareil doit réessayer.
			return nil, http.StatusConflict
		}
	}
}

func (l *relayLink) detach(hold time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut()
	close(l.free)
	l.cut, l.free = nil, nil
	if !l.closed {
		l.timer = time.AfterFunc(hold, l.close)
	}
}

func (u *relayUsage) remember(l *relayLink) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.links == nil {
		u.links = map[string]*relayLink{}
	}
	u.links[l.id] = l
}

func (u *relayUsage) forget(l *relayLink) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.links, l.id)
}

func (u *relayUsage) find(id string) *relayLink {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.links[id]
}

// evict termine une connexion de l'utilisateur en attente de reprise.
func (u *relayUsage) evict(user string) bool {
	u.mu.Lock()
	var old *relayLink
	for _, l := range u.links {
		l.mu.Lock()
		waiting := l.free == nil && l.timer != nil
		l.mu.Unlock()
		if waiting && l.user == user {
			old = l
			break
		}
	}
	u.mu.Unlock()
	if old != nil {
		old.close()
	}
	return old != nil
}

func (s *Server) relayResume(w http.ResponseWriter, r *http.Request, key, id, received string) {
	l := s.relays.find(id)
	from, err := strconv.ParseInt(received, 10, 64)
	if l == nil || l.key != key || err != nil {
		writeErr(w, http.StatusGone, "connexion terminée")
		return
	}
	ctx, refused := l.attach(r.Context())
	if refused != 0 {
		writeErr(w, refused, "connexion terminée ou occupée")
		return
	}
	if !l.confirm(from) {
		l.detach(s.relayHold())
		writeErr(w, http.StatusGone, "reprise impossible")
		return
	}
	ws, err := relayAccept(w, r)
	if err != nil {
		l.detach(s.relayHold())
		return
	}
	s.relayRun(ctx, r, l, ws, from)
}

func (s *Server) relayServe(r *http.Request, l *relayLink, ws *websocket.Conn, from int64) {
	ctx, refused := l.attach(r.Context())
	if refused != 0 {
		ws.CloseNow()
		return
	}
	s.relayRun(ctx, r, l, ws, from)
}

// relayRun fait vivre un WebSocket jusqu'à sa fin ; la connexion lui survit
// s'il s'est coupé sans fin voulue.
func (s *Server) relayRun(ctx context.Context, r *http.Request, l *relayLink, ws *websocket.Conn, from int64) {
	defer ws.CloseNow()
	v2 := ws.Subprotocol() == relayV2
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var over, writing atomic.Bool // fin voulue ; remise à la machine en cours
	var wg sync.WaitGroup
	wg.Go(func() {
		defer cancel()
		if s.relayPings(ctx, r, l, ws, &writing) {
			over.Store(true)
		}
	})
	wg.Go(func() {
		defer cancel()
		if l.receive(ctx, ws, v2, &writing) {
			over.Store(true)
		}
	})
	if l.send(ctx, ws, v2, from, relayHello{ID: l.id, Hold: int(s.relayHold().Seconds()), Ping: int(s.relayPing().Seconds())}) {
		over.Store(true)
	}
	cancel()
	if over.Load() || !v2 {
		// Avant wg.Wait : une écriture bloquée vers la machine s'arrête ici.
		l.close()
	}
	ws.CloseNow()
	wg.Wait()
	l.detach(s.relayHold())
}

// relayPings garde la connexion ouverte à travers les proxys. Vrai : l'appareil
// n'est plus autorisé (vérifié à chaque signal).
func (s *Server) relayPings(ctx context.Context, r *http.Request, l *relayLink, ws *websocket.Conn, writing *atomic.Bool) bool {
	tick := time.NewTicker(s.relayPing())
	defer tick.Stop()
	misses, seen := 0, int64(0)
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
		if _, _, err := s.opt.Auth.Resolve(r); errors.Is(err, auth.ErrUnauthenticated) || errors.Is(err, auth.ErrForbidden) {
			ws.Close(websocket.StatusPolicyViolation, "appareil révoqué")
			return true
		}
		pctx, done := context.WithTimeout(ctx, s.relayPing())
		err := ws.Ping(pctx)
		done()
		// Un transfert qui avance, ou une machine lente à lire, vaut une réponse.
		if n := l.bytes.Load(); err == nil || n != seen || writing.Load() {
			misses, seen = 0, n
		} else if misses++; misses >= relayMisses {
			return false
		}
	}
}

// receive remet à la machine ce que l'appareil envoie. Vrai : fin voulue.
func (l *relayLink) receive(ctx context.Context, ws *websocket.Conn, v2 bool, writing *atomic.Bool) bool {
	buf := make([]byte, relayFrame)
	for {
		typ, rd, err := ws.Reader(ctx)
		if err != nil {
			return websocket.CloseStatus(err) == websocket.StatusNormalClosure
		}
		if typ == websocket.MessageText {
			// En entier : le réseau peut livrer le message en plusieurs morceaux.
			b, err := io.ReadAll(rd)
			if err != nil {
				return false
			}
			total, err := strconv.ParseInt(strings.TrimPrefix(string(b), "a"), 10, 64)
			if !v2 || err != nil || !l.confirm(total) {
				return true
			}
			continue
		}
		for {
			n, err := rd.Read(buf)
			if n > 0 {
				l.bytes.Add(int64(n))
				// Machine déjà partie : ses derniers octets restent à livrer.
				writing.Store(true)
				_, _ = l.conn.Write(buf[:n])
				writing.Store(false)
				l.mu.Lock()
				l.received += int64(n)
				l.mu.Unlock()
				signal(l.wake)
			}
			if err != nil {
				break
			}
		}
	}
}

// send transmet à l'appareil les octets de la machine à partir de pos, et les
// confirmations. Vrai : tout est livré et la machine a fini.
func (l *relayLink) send(ctx context.Context, ws *websocket.Conn, v2 bool, pos int64, hello relayHello) bool {
	l.mu.Lock()
	acked := l.received
	l.mu.Unlock()
	if v2 {
		hello.Received = acked
		b, _ := json.Marshal(hello)
		if ws.Write(ctx, websocket.MessageText, b) != nil {
			return false
		}
	}
	due, armed := false, false
	tick := time.NewTimer(relayAckTime)
	tick.Stop()
	defer tick.Stop()
	for {
		l.mu.Lock()
		if pos < l.base { // l'appareil confirme ce qu'il n'a pas reçu
			l.mu.Unlock()
			return true
		}
		data := l.buf[pos-l.base:]
		left, received := len(l.buf), l.received
		eof := l.eof
		l.mu.Unlock()
		switch {
		case v2 && received > acked && (due || received-acked >= relayAckBytes):
			if ws.Write(ctx, websocket.MessageText, []byte("a"+strconv.FormatInt(received, 10))) != nil {
				return false
			}
			acked, due = received, false
			continue
		case len(data) > 0:
			data = data[:min(len(data), relayFrame)]
			if ws.Write(ctx, websocket.MessageBinary, data) != nil {
				return false
			}
			pos += int64(len(data))
			if !v2 {
				l.confirm(pos)
			}
			continue
		case eof && left == 0:
			ws.Close(websocket.StatusNormalClosure, "")
			return true
		}
		if v2 && received > acked && !armed {
			tick.Reset(relayAckTime)
			armed = true
		}
		select {
		case <-ctx.Done():
			return false
		case <-l.wake:
		case <-tick.C:
			due, armed = true, false
		}
	}
}

func (s *Server) relayHold() time.Duration {
	if s.holdFor > 0 {
		return s.holdFor
	}
	return relayHold
}

func (s *Server) relayPing() time.Duration {
	if s.pingEvery > 0 {
		return s.pingEvery
	}
	return relayPing
}
