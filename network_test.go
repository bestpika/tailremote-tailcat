package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTailcatNetwork(t *testing.T) {
	if os.Getenv("TRTC_NETWORK_TEST") != "1" {
		t.Skip("設定 TRTC_NETWORK_TEST=1 才使用外部網路")
	}
	rtc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer rtc.Close()
	deleted := make(chan struct{}, 1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/offer":
			sdp := strings.ReplaceAll(sample, "55001", strconv.Itoa(rtc.LocalAddr().(*net.UDPAddr).Port))
			jsonReply(w, 200, map[string]string{"sessionID": "test", "sdp": sdp})
		case "DELETE /api/sessions/test":
			deleted <- struct{}{}
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	a := &launcher{dir: t.TempDir(), host: &host{base: up.URL}}
	a.start(t.Context(), []string{"tailcat"}, "running")
	defer a.stop("all")
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	inv, err := a.invite(ctx, "tailcat")
	if err != nil {
		t.Fatal(err)
	}
	b := &launcher{}
	c, err := b.connect(inv.Value)
	if err != nil {
		t.Fatal(err)
	}
	defer b.disconnect(c.ID)
	for c.State != "connected" {
		select {
		case <-ctx.Done():
			t.Fatal("配對逾時")
		case <-time.After(100 * time.Millisecond):
		}
		if p := a.snapshot().Connections; len(p) == 1 && p[0].State == "pending" {
			if p[0].Peer != c.Peer || !a.decide(p[0].ID, true) {
				t.Fatal("核准失敗")
			}
			t.Log("已核對公鑰並核准")
		}
		c = b.snapshot().Connections[0]
		if c.State == "failed" {
			t.Fatal(c.Error.Code)
		}
	}
	t.Log("心跳成功，路徑：", a.snapshot().Connections[0].Route)
	b.mu.Lock()
	b.viewer.login = "test"
	b.mu.Unlock()
	// 測試環境不依賴作業系統對隨機 .localhost 子網域的 DNS 解析。
	u, _ := url.Parse(c.URL)
	client := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp4", "127.0.0.1:"+u.Port())
	}}, Timeout: 20 * time.Second}
	defer client.CloseIdleConnections()
	login, err := client.PostForm(c.URL+"/enter", url.Values{"code": {"test"}})
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	if len(login.Cookies()) != 1 {
		t.Fatal("桌面登入失敗")
	}
	body, _ := json.Marshal(map[string]string{"sdp": sample})
	req, _ := http.NewRequest("POST", c.URL+"/api/offer", bytes.NewReader(body))
	req.Header.Set("Origin", c.URL)
	req.AddCookie(login.Cookies()[0])
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var reply struct{ SDP string }
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&reply) != nil {
		t.Fatal("協商失敗", res.StatusCode)
	}
	_, port, err := rewrite(reply.SDP, netip.AddrPortFrom(loop, 1024), true)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(loop, port)))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	until := time.Now().Add(10 * time.Second)
	rtc.SetDeadline(until)
	peer.SetDeadline(until)
	buf := make([]byte, 1500)
	if _, err = peer.Write([]byte("ice")); err != nil {
		t.Fatal(err)
	}
	n, addr, err := rtc.ReadFromUDP(buf)
	if err != nil || string(buf[:n]) != "ice" {
		t.Fatal("主控至被控", err)
	}
	frame := bytes.Repeat([]byte{0x42}, 1200)
	if _, err = rtc.WriteToUDP(frame, addr); err != nil {
		t.Fatal(err)
	}
	if n, err = peer.Read(buf); err != nil || !bytes.Equal(buf[:n], frame) {
		t.Fatal("被控至主控", err)
	}
	t.Log("HTTP、SDP、雙向 UDP 及 1200 位元組封包成功")
	a.stop("tailcat")
	select {
	case <-deleted:
	case <-time.After(time.Second):
		t.Fatal("未回收上游工作階段")
	}
}
