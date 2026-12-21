package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/tailcat"
	"golang.org/x/time/rate"
	"tailscale.com/ipn/store/mem"
	"tailscale.com/tsnet"
	"tailscale.com/types/key"
)

var modes = []string{"tailcat", "tsnet", "funnel"}

type problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type share struct {
	Mode  string   `json:"mode"`
	State string   `json:"state"`
	URL   string   `json:"privateUrl,omitempty"`
	Error *problem `json:"error,omitempty"`
}
type connection struct {
	ID      string     `json:"id"`
	Mode    string     `json:"mode"`
	State   string     `json:"state"`
	Peer    string     `json:"peer,omitempty"`
	Route   string     `json:"route"`
	Expires *time.Time `json:"expiresAt,omitempty"`
	URL     string     `json:"desktopUrl,omitempty"`
	Error   *problem   `json:"error,omitempty"`
}
type status struct {
	Shares      []share      `json:"shares"`
	Connections []connection `json:"connections"`
	Pending     bool         `json:"restorePending"`
}
type session struct {
	connection
	ctx      context.Context
	cancel   context.CancelFunc
	decision chan bool
	desk     *desktop
	server   *tailcat.Server
	watch    *time.Timer
	login    string
}
type entry struct {
	share
	ctx            context.Context
	stop           context.CancelFunc
	ticket, origin string
	until          time.Time
	retire         func()
}
type launcher struct {
	dir            string
	op             sync.Mutex
	mu             sync.Mutex
	host           *host
	pending        bool
	entries        map[string]*entry
	node           *tsnet.Server
	auth           string
	active, viewer *session
}

func (a *launcher) snapshot() status {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := status{Pending: a.pending, Connections: []connection{}}
	for _, mode := range modes {
		s := share{Mode: mode, State: "off"}
		if e := a.entries[mode]; e != nil {
			s = e.share
		}
		out.Shares = append(out.Shares, s)
	}
	for _, s := range []*session{a.active, a.viewer} {
		if s == nil {
			continue
		}
		c := s.connection
		if s.server != nil && s.ctx.Err() == nil {
			for _, peer := range s.server.Status().Peer {
				if peer.CurAddr != "" {
					c.Route = "direct"
				} else if peer.Relay != "" {
					c.Route = "derp"
				}
			}
		}
		out.Connections = append(out.Connections, c)
	}
	return out
}

func quiet(string, ...any) {}

func serveHTTP(ctx context.Context, l net.Listener, h http.Handler) *http.Server {
	s := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32768, ErrorLog: log.New(io.Discard, "", 0)}
	context.AfterFunc(ctx, func() { s.Close() })
	go s.Serve(l)
	return s
}

func (a *launcher) start(ctx context.Context, want []string, source string) {
	a.op.Lock()
	defer a.op.Unlock()
	a.mu.Lock()
	if a.entries == nil {
		a.entries = map[string]*entry{}
	}
	need := a.host == nil
	a.mu.Unlock()
	var err error
	if need {
		var h *host
		if err = recoverHost(a.dir); err == nil {
			h, err = prepare(ctx, a.dir, source)
		}
		if err != nil && recoverHost(a.dir) != nil {
			err = pending
		}
		a.mu.Lock()
		a.host = h
		a.pending = err == pending
		a.mu.Unlock()
	}
	for _, mode := range want {
		a.mu.Lock()
		if prev := a.entries[mode]; prev != nil && prev.State != "failed" {
			a.mu.Unlock()
			continue
		}
		e := &entry{share: share{Mode: mode, State: "starting"}}
		e.ctx, e.stop = context.WithCancel(context.Background())
		a.entries[mode] = e
		switch {
		case err != nil:
			e.State = "failed"
			e.Error = &problem{err.Error(), "請檢查官方主機版本、隔離規則及還原紀錄。"}
			e.stop()
		case mode == "tailcat":
			e.State = "ready"
		default:
			if a.node == nil {
				a.node = &tsnet.Server{Hostname: "tailremote-tailcat", Dir: filepath.Join(a.dir, "tsnet"), Ephemeral: true, Store: &mem.Store{}, Logf: quiet, UserLogf: func(format string, args ...any) {
					for _, v := range strings.Fields(fmt.Sprintf(format, args...)) {
						if strings.HasPrefix(v, "https://login.tailscale.com/") {
							a.mu.Lock()
							a.auth = v
							a.mu.Unlock()
						}
					}
				}}
			}
			go a.publish(e, a.node)
		}
		a.mu.Unlock()
	}
}

func (a *launcher) publish(e *entry, n *tsnet.Server) {
	ctx, cancel := context.WithTimeout(e.ctx, 3*time.Minute)
	defer cancel()
	st, err := n.Up(ctx)
	var l net.Listener
	var h http.Handler
	var origin string
	if err == nil && len(st.CertDomains) > 0 && ctx.Err() == nil {
		origin = "https://" + st.CertDomains[0]
		if e.Mode == "tsnet" {
			l, err = n.ListenTLS("tcp", ":443")
			h = a.private(n, e, origin)
		} else {
			origin += ":8443"
			l, err = n.ListenFunnel("tcp", ":8443", tsnet.FunnelOnly())
			h = a.pair(e, origin)
		}
	}
	a.mu.Lock()
	if a.entries[e.Mode] != e || e.ctx.Err() != nil {
		a.mu.Unlock()
		if l != nil {
			l.Close()
		}
		return
	}
	a.auth = ""
	if err != nil || l == nil {
		e.State = "failed"
		e.Error = &problem{"TAILNET_UNAVAILABLE", "請檢查登入、MagicDNS、HTTPS 與 Funnel 政策。"}
		e.stop()
		a.mu.Unlock()
		a.cleanup()
		return
	}
	e.origin = origin
	if e.Mode == "tsnet" {
		e.URL = origin
	}
	serveHTTP(e.ctx, l, h)
	e.State = "ready"
	a.mu.Unlock()
}

func (a *launcher) cleanup() {
	a.op.Lock()
	defer a.op.Unlock()
	a.release()
}

// 最後一個使用者離開後才釋放共用節點及還原 Direct。
func (a *launcher) release() {
	a.mu.Lock()
	keep, node := false, false
	for _, e := range a.entries {
		if e.ctx.Err() == nil {
			keep = true
			node = node || e.Mode != "tailcat"
		}
	}
	var n *tsnet.Server
	if !node {
		n = a.node
		a.node = nil
		a.auth = ""
	}
	if !keep {
		a.host = nil
	}
	a.mu.Unlock()
	if n != nil {
		n.Close()
	}
	if !keep {
		err := recoverHost(a.dir)
		a.mu.Lock()
		a.pending = err != nil
		a.mu.Unlock()
	}
}

func (a *launcher) stop(mode string) {
	a.op.Lock()
	defer a.op.Unlock()
	a.mu.Lock()
	for k, e := range a.entries {
		if mode == "all" || mode == k {
			e.stop()
			if e.retire != nil {
				e.retire()
			}
			delete(a.entries, k)
		}
	}
	s := a.active
	a.mu.Unlock()
	if s != nil && (mode == "all" || mode == s.Mode) {
		a.disconnect(s.ID)
	}
	a.release()
}

func (a *launcher) disconnect(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, slot := range []**session{&a.active, &a.viewer} {
		s := *slot
		if s == nil || s.ID != id {
			continue
		}
		s.cancel()
		if s.watch != nil {
			s.watch.Stop()
		}
		if s.desk != nil {
			s.desk.close()
		}
		*slot = nil
		return true
	}
	return false
}

func (a *launcher) decide(id string, yes bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.active
	if s == nil || s.ID != id || s.State != "pending" || s.ctx.Err() != nil || !time.Now().Before(*s.Expires) {
		return false
	}
	s.State = "connecting"
	s.decision <- yes
	return true
}

func (a *launcher) request(r *http.Request, e *entry, ticket, peer string) *session {
	a.mu.Lock()
	until := time.Now().Add(time.Minute)
	if a.entries[e.Mode] != e || e.ctx.Err() != nil || a.active != nil || e.State != "ready" {
		a.mu.Unlock()
		return nil
	}
	if e.Mode != "tsnet" {
		if ticket == "" || ticket != e.ticket || !time.Now().Before(e.until) {
			a.mu.Unlock()
			return nil
		}
		e.ticket = ""
		if e.until.Before(until) {
			until = e.until
		}
	}
	s := &session{connection: connection{ID: rand.Text()[:12], Peer: peer, Mode: e.Mode, State: "pending", Expires: &until, Route: "unknown"}, decision: make(chan bool, 1)}
	s.ctx, s.cancel = context.WithCancel(e.ctx)
	s.desk = &desktop{ctx: s.ctx, host: a.host}
	a.active = s
	a.mu.Unlock()
	select {
	case yes := <-s.decision:
		if yes && r.Context().Err() == nil && s.ctx.Err() == nil && time.Now().Before(until) {
			return s
		}
	case <-time.After(time.Until(until)):
	case <-s.ctx.Done():
	case <-r.Context().Done():
	}
	a.disconnect(s.ID)
	return nil
}

type invitation struct {
	Value   string    `json:"invitation"`
	Expires time.Time `json:"expiresAt"`
}

func (a *launcher) invite(ctx context.Context, mode string) (invitation, error) {
	a.mu.Lock()
	e := a.entries[mode]
	if e == nil || e.State != "ready" || mode == "tsnet" || a.active != nil {
		a.mu.Unlock()
		return invitation{}, errors.New("NOT_READY")
	}
	base := e.origin
	a.mu.Unlock()
	var retire func()
	if mode == "tailcat" {
		tc := &tailcat.Server{Logf: quiet}
		l, err := tc.Listen(ctx, "tcp", ":80")
		if err != nil {
			tc.Close()
			return invitation{}, errors.New("TAILCAT_UNAVAILABLE")
		}
		base = string(tc.TailcatAddr())
		srv := serveHTTP(e.ctx, l, a.pair(e, ""))
		retire = sync.OnceFunc(func() { go func() { srv.Close(); tc.Close() }() })
		time.AfterFunc(2*time.Minute+5*time.Second, retire)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if e.ctx.Err() != nil || a.active != nil {
		if retire != nil {
			retire()
		}
		return invitation{}, errors.New("NOT_READY")
	}
	if e.retire != nil {
		e.retire()
	}
	e.retire = retire
	e.ticket = rand.Text()
	e.until = time.Now().Add(2 * time.Minute)
	return invitation{base + "#" + e.ticket, e.until}, nil
}

type exchange struct {
	Ticket string         `json:"ticket"`
	Public key.NodePublic `json:"clientPublicKey"`
}
type grant struct {
	Addr    tailcat.Addr `json:"address"`
	Expires time.Time    `json:"expiresAt"`
}

func sourceLink() string {
	return `https://github.com/bestpika/tailremote-tailcat/releases/tag/v` + version
}
func (a *launcher) pair(e *entry, origin string) http.Handler {
	limit := rate.NewLimiter(rate.Every(3*time.Second), 8)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if origin != "" && "https://"+r.Host != origin {
			http.NotFound(w, r)
			return
		}
		if origin != "" && r.Method == "GET" && r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html lang="zh-Hant"><title>TailRemote Tailcat</title><h1>TailRemote Tailcat</h1><p>請將完整邀請連結貼到主控端啟動器。</p><a href="%s">下載啟動器與原始碼</a></html>`, sourceLink())
			return
		}
		if r.Method != "POST" || r.URL.Path != "/pair/v1/exchange" || r.Header.Get("Origin") != "" {
			http.NotFound(w, r)
			return
		}
		deny := func(code int) { jsonReply(w, code, problem{"PAIR_DENIED", "配對未獲核准或邀請已失效。"}) }
		if !limit.Allow() {
			deny(429)
			return
		}
		var x exchange
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&x) != nil || x.Public.IsZero() {
			deny(400)
			return
		}
		s := a.request(r, e, x.Ticket, x.Public.UntypedHexString()[:16])
		if s == nil {
			deny(403)
			return
		}
		tc := &tailcat.Server{AllowedClients: []key.NodePublic{x.Public}, Logf: quiet}
		ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
		defer cancel()
		l, err := tc.Listen(ctx, "tcp", ":80")
		if err != nil || r.Context().Err() != nil || s.ctx.Err() != nil {
			tc.Close()
			a.disconnect(s.ID)
			deny(503)
			return
		}
		context.AfterFunc(s.ctx, func() { tc.Close() })
		s.desk.open = func(ctx context.Context, m *media) error {
			ln, err := tc.Listen(ctx, "udp", ":0")
			if err != nil {
				return err
			}
			m.public = netip.AddrPortFrom(loop, uint16(ln.Addr().(*net.UDPAddr).Port))
			context.AfterFunc(ctx, func() { ln.Close() })
			go func() {
				timer := time.AfterFunc(time.Minute, func() { ln.Close() })
				conn, err := ln.Accept()
				timer.Stop()
				if err == nil {
					bridge(ctx, m, conn)
				}
			}()
			return nil
		}
		a.mu.Lock()
		if a.active != s {
			a.mu.Unlock()
			deny(403)
			return
		}
		s.server = tc
		s.watch = time.AfterFunc(time.Minute, func() { a.disconnect(s.ID) })
		s.Expires = nil
		a.mu.Unlock()
		serveHTTP(s.ctx, l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/end" && r.Method == "POST" {
				go a.disconnect(s.ID)
				return
			}
			a.mu.Lock()
			if a.active == s {
				s.watch.Reset(time.Minute)
				s.State = "connected"
			}
			a.mu.Unlock()
			if r.URL.Path == "/heartbeat" {
				w.WriteHeader(204)
				return
			}
			s.desk.ServeHTTP(w, r)
		}))
		jsonReply(w, 200, grant{tc.TailcatAddr(), time.Now().Add(time.Minute)})
	})
}

// 瀏覽器的第一個 ICE 封包可能先於 TailRTC 送達。
type localMedia struct{ *media }

func (m localMedia) Close() error                { return m.socket.Close() }
func (m localMedia) Write(p []byte) (int, error) { return m.socket.WriteToUDPAddrPort(p, m.target) }
func (m localMedia) Read(p []byte) (int, error) {
	for {
		n, addr, err := m.socket.ReadFromUDPAddrPort(p)
		if err != nil || addr == m.target {
			return n, err
		}
	}
}
func bridge(ctx context.Context, m *media, c net.Conn) {
	closeBoth := func() { c.Close(); m.socket.Close() }
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	pump := func(dst io.Writer, src io.Reader) {
		defer closeBoth()
		b := make([]byte, 65536)
		for {
			n, e := src.Read(b)
			if e != nil || n > tailcat.MaxUDPPayload {
				return
			}
			if _, e = dst.Write(b[:n]); e != nil {
				return
			}
		}
	}
	go pump(localMedia{m}, c)
	pump(c, localMedia{m})
}

func (a *launcher) private(n *tsnet.Server, e *entry, origin string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		if "https://"+r.Host != origin || !sameSite(r, origin) {
			http.NotFound(w, r)
			return
		}
		lc, err := n.LocalClient()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		info, err := lc.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil || info.Node == nil || info.UserProfile == nil {
			http.NotFound(w, r)
			return
		}
		peer := fmt.Sprintf("%s / %s / %d", info.UserProfile.LoginName, info.Node.Name, info.Node.ID)
		a.mu.Lock()
		s := a.active
		ok := s != nil && s.Mode == "tsnet" && s.Peer == peer && s.State == "connected"
		a.mu.Unlock()
		if ok {
			s.desk.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.Method == "GET" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html lang="zh-Hant"><title>TailRemote Tailcat</title><form method="POST"><button>要求控制</button></form><a href="%s">原始碼</a></html>`, sourceLink())
			return
		}
		if r.Method != "POST" || s != nil {
			http.Error(w, "BUSY", 409)
			return
		}
		var remote netip.Addr
		for _, p := range info.Node.Addresses {
			if p.Addr().Is4() {
				remote = p.Addr()
				break
			}
		}
		local, _ := n.TailscaleIPs()
		if !local.Is4() || !remote.Is4() {
			http.Error(w, "IPV4_REQUIRED", 503)
			return
		}
		s = a.request(r, e, "", peer)
		if s == nil {
			http.Error(w, "DENIED", 403)
			return
		}
		s.desk.open = func(ctx context.Context, m *media) error {
			pc, err := n.ListenPacket("udp4", local.String()+":0")
			if err != nil {
				return err
			}
			m.public, err = netip.ParseAddrPort(pc.LocalAddr().String())
			if err != nil {
				pc.Close()
				return err
			}
			go relay(ctx, pc, func(p netip.AddrPort) bool { return p.Addr() == remote }, localMedia{m}, 65507)
			return nil
		}
		a.mu.Lock()
		s.State = "connected"
		s.Expires = nil
		a.mu.Unlock()
		http.Redirect(w, r, "/", 303)
	})
}

func sameSite(r *http.Request, origin string) bool {
	if o := r.Header.Get("Origin"); o != "" {
		return o == origin
	}
	site := r.Header.Get("Sec-Fetch-Site")
	return r.Method == "GET" && (site == "" || site == "none" || site == "same-origin")
}
