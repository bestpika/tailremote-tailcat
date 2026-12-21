package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
)

// 發布時由標籤覆寫。
var version = "2026.355.1"

const usage = `tailremote-tailcat [gui | connect] [--no-browser]
  serve [--tailcat] [--tsnet] [--funnel] [--source running|installed|portable]
  invite [--tailcat | --funnel]
  status [--json]
  approve | reject | disconnect <識別碼>
  stop [--tailcat | --tsnet | --funnel]
  version [--json]
serve 會視需要開啟 Direct Network；--funnel 會公開配對頁。
請保留第一個終端機，以 Ctrl+C 結束程式。`

var unavailable = errors.New("MANAGER_UNAVAILABLE：請執行 gui 或確認管理服務已啟動。")

type control struct {
	Port  uint16
	Token string
}

func (c control) base() string {
	return "http://127.0.0.1:" + strconv.Itoa(int(c.Port))
}

func (c control) call(ctx context.Context, method, path string, body, result any) error {
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+"/v1/"+path, bytes.NewReader(data))
	if err != nil {
		return unavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: localHTTP.Transport, Timeout: 3 * time.Minute, CheckRedirect: noRedirect}
	res, err := client.Do(req)
	if err != nil {
		return unavailable
	}
	defer res.Body.Close()
	d := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode/100 != 2 {
		var p problem
		if d.Decode(&p) != nil || p.Code == "" {
			return unavailable
		}
		return fmt.Errorf("%s：%s", p.Code, p.Message)
	}
	if result != nil && d.Decode(result) != nil {
		return unavailable
	}
	return nil
}

func (c control) gui(ctx context.Context, manual bool) error {
	fmt.Println("管理頁：", c.base())
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "請在互動終端機執行 gui 取得登入碼。")
		return nil
	}
	var login struct{ Code string }
	if err := c.call(ctx, "POST", "code", nil, &login); err != nil {
		return err
	}
	fmt.Println("一次性登入碼（兩分鐘）：", login.Code)
	if manual {
		return nil
	}
	cmd := exec.Command("xdg-open", c.base())
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", c.base())
	case "darwin":
		cmd = exec.Command("open", c.base())
	}
	if cmd.Start() != nil {
		fmt.Fprintln(os.Stderr, "請手動開啟管理頁。")
	} else {
		go cmd.Wait()
	}
	return nil
}

func (s status) print() {
	for _, e := range s.Shares {
		fmt.Println(e.Mode, e.State, e.URL)
		if e.Error != nil {
			fmt.Fprintln(os.Stderr, e.Error.Code, e.Error.Message)
		}
	}
	for _, c := range s.Connections {
		fmt.Println(c.ID, c.Mode, c.State, c.Peer, c.Route)
		if c.Error != nil {
			fmt.Fprintln(os.Stderr, c.Error.Code, c.Error.Message)
		}
	}
	if s.Pending {
		fmt.Fprintln(os.Stderr, "RESTORE_PENDING：請在 TailRemote 檢查 Direct 設定。")
	}
}

func run(ctx context.Context, args []string, dir string) (err error) {
	cmd := "gui"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if cmd == "--help" || slices.Contains(args, "--help") {
		fmt.Println(usage)
		return nil
	}
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var jsonOut, manual bool
	var id string
	var selected [3]bool
	source := "running"
	switch cmd {
	case "gui", "connect":
		f.BoolVar(&manual, "no-browser", false, "")
	case "version", "status":
		f.BoolVar(&jsonOut, "json", false, "")
	case "serve", "invite", "stop":
		for i, m := range modes {
			if cmd != "invite" || m != "tsnet" {
				f.BoolVar(&selected[i], m, false, "")
			}
		}
		if cmd == "serve" {
			f.StringVar(&source, "source", source, "")
		}
	case "approve", "reject", "disconnect":
		if len(args) != 1 || len(args[0]) != 12 || strings.Trim(args[0], "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			return errors.New(usage)
		}
		id, args = args[0], nil
	default:
		return errors.New(usage)
	}
	if f.Parse(args) != nil || f.NArg() != 0 || !slices.Contains([]string{"running", "installed", "portable"}, source) {
		return errors.New(usage)
	}
	if cmd == "version" {
		if jsonOut {
			return json.NewEncoder(os.Stdout).Encode(map[string]string{"version": version})
		}
		fmt.Println(version)
		return nil
	}
	var want []string
	for i, b := range selected {
		if b {
			want = append(want, modes[i])
		}
	}
	if len(want) > 1 && cmd != "serve" {
		return errors.New(usage)
	}
	if len(want) == 0 {
		want = []string{"tailcat"}
		if cmd == "stop" {
			want[0] = "all"
		}
	}
	if (cmd == "invite" || cmd == "connect") && !term.IsTerminal(int(os.Stdout.Fd())) || cmd == "connect" && !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("INTERACTIVE_REQUIRED：請在互動終端機操作。")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, "control.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	owner, err := lock(file)
	if err != nil {
		return err
	}
	record := filepath.Join(dir, "control.json")
	var c control
	var a *launcher
	if owner {
		if cmd != "gui" && cmd != "serve" && cmd != "connect" {
			return unavailable
		}
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return e
		}
		c = control{uint16(l.Addr().(*net.TCPAddr).Port), rand.Text()}
		a = &launcher{dir: dir, pending: recoverHost(dir) != nil}
		srv := serveHTTP(ctx, l, a.management(l.Addr().String(), c.Token, http.HandlerFunc(page)))
		defer func() {
			srv.Close()
			os.Remove(record)
			a.stop("all")
			for _, s := range a.snapshot().Connections {
				a.disconnect(s.ID)
			}
			if a.snapshot().Pending {
				err = errors.Join(err, pending)
			}
		}()
		data, _ := json.Marshal(c)
		if err = os.WriteFile(record, data, 0600); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "管理服務已啟動。請保留此視窗，以 Ctrl+C 結束。")
		if a.snapshot().Pending {
			fmt.Fprintln(os.Stderr, pending)
		}
	} else {
		data, e := os.ReadFile(record)
		if e != nil || json.Unmarshal(data, &c) != nil || c.Port == 0 || c.Token == "" {
			return unavailable
		}
	}
	var state status
	switch cmd {
	case "status":
		if err = c.call(ctx, "GET", "status", nil, &state); err != nil {
			return err
		}
		if jsonOut {
			return json.NewEncoder(os.Stdout).Encode(state)
		}
		state.print()
		return nil
	case "approve", "reject":
		return c.call(ctx, "POST", "requests/"+id+"/decision", map[string]string{"decision": cmd}, nil)
	case "disconnect":
		return c.call(ctx, "DELETE", "sessions/"+id, nil, nil)
	case "stop":
		if err = c.call(ctx, "DELETE", "shares/"+want[0], nil, &state); err != nil {
			return err
		}
		state.print()
		if state.Pending {
			return pending
		}
		return nil
	case "invite":
		var inv invitation
		if err = c.call(ctx, "POST", "invitations", map[string]string{"mode": want[0]}, &inv); err != nil {
			return err
		}
		fmt.Println("有效至", inv.Expires.Local().Format(time.TimeOnly))
		fmt.Println(inv.Value)
		return nil
	case "gui":
		if err = c.gui(ctx, manual); err != nil {
			return err
		}
		if owner {
			<-ctx.Done()
		}
		return nil
	case "connect":
		fmt.Fprint(os.Stderr, "貼上邀請：")
		secret, e := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if e != nil {
			return errors.New("INPUT_FAILED：讀取邀請失敗。")
		}
		var s connection
		if err = c.call(ctx, "POST", "connections", map[string]string{"invitation": string(secret)}, &s); err != nil {
			return err
		}
		fmt.Println("請與被控端比對：", s.Peer)
		if err = c.gui(ctx, manual); err != nil {
			return err
		}
		if !owner {
			return nil
		}
		state = a.snapshot()
	case "serve":
		if err = c.call(ctx, "POST", "shares", map[string]any{"modes": want, "source": source}, &state); err != nil {
			return err
		}
	}
	var last, login string
	var failed error
	for {
		data, _ := json.Marshal(state)
		if string(data) != last {
			state.print()
			last = string(data)
		}
		live, starting := false, false
		for _, s := range state.Shares {
			live = live || s.State == "ready" || s.State == "starting"
			starting = starting || s.State == "starting"
			if s.State == "failed" && slices.Contains(want, s.Mode) {
				failed = errors.New("SHARE_FAILED：部分或全部入口啟動失敗。")
			}
		}
		for _, s := range state.Connections {
			if s.State == "failed" {
				failed = errors.New("CONNECTION_LOST：請重新取得邀請。")
			} else {
				live = true
			}
		}
		if !live || !owner && !starting {
			return failed
		}
		if starting && term.IsTerminal(int(os.Stdout.Fd())) {
			var auth struct{ URL string }
			if c.call(ctx, "GET", "authorization", nil, &auth) == nil && auth.URL != "" && auth.URL != login {
				login = auth.URL
				fmt.Println("授權 Tailscale：", login)
			}
		}
		select {
		case <-ctx.Done():
			return failed
		case <-time.After(time.Second):
		}
		if owner {
			state = a.snapshot()
		} else if err = c.call(ctx, "GET", "status", nil, &state); err != nil {
			return err
		}
	}
}

func main() {
	dir, err := os.UserConfigDir()
	if err == nil {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err = run(ctx, os.Args[1:], filepath.Join(dir, "tailremote-tailcat"))
		cancel()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
