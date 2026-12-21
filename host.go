package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	hostAPI     = "http://127.0.0.1:17581"
	hostURL     = "https://github.com/LewisOrton/tailremote/releases/download/v2.3.2/TailRemote-2.3.2-windows-x64.zip"
	archiveHash = "f9fe8c077369fd553e65d6dc11e35d1b795311d7ac2f5220b066eabcbe768850"
	exeHash     = "c106aa9027b280454af9782ba0d15d89e2689bfc495ad4d43f98682b3794951a"
)

var (
	exposed      = errors.New("DIRECT_EXPOSED")
	unverified   = errors.New("ARTIFACT_UNVERIFIED")
	incompatible = errors.New("HOST_INCOMPATIBLE")
	pending      = errors.New("RESTORE_PENDING")
	localHTTP    = &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{}, CheckRedirect: noRedirect}
)

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

type hostState struct {
	Platform      string
	LocalSettings bool
	Connections   int
	Update        struct{ Current string }
	Direct        struct {
		Enabled      bool
		Port         uint16
		Token, Error string
	}
}

func localCall(ctx context.Context, base, path string, body any) (*http.Response, error) {
	var data []byte
	method := "GET"
	if body != nil {
		method = "POST"
		data, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Origin", base)
	req.Header.Set("Content-Type", "application/json")
	res, err := localHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode/100 != 2 {
		res.Body.Close()
		return nil, incompatible
	}
	return res, nil
}

func inspect(ctx context.Context) (h hostState, err error) {
	res, err := localCall(ctx, hostAPI, "/api/status", nil)
	if err != nil {
		return h, err
	}
	defer res.Body.Close()
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&h)
	if err != nil || h.Platform != "windows" || !h.LocalSettings || strings.TrimPrefix(h.Update.Current, "v") != "2.3.2" || h.Direct.Port == 0 {
		return h, incompatible
	}
	return h, nil
}

func powershell(ctx context.Context, path, script string) string {
	cmd := exec.CommandContext(ctx, filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference='Stop'; [Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); `+script)
	// 避免從 PowerShell 7 繼承不相容的簽章與網路管理模組。
	cmd.Env = append(os.Environ(), "PSModulePath="+filepath.Join(filepath.Dir(cmd.Path), "Modules"), "TR_HOST_PATH="+path)
	data, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func verified(ctx context.Context, path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && fmt.Sprintf("%x", sha256.Sum256(data)) == exeHash && powershell(ctx, path, `(Get-AuthenticodeSignature -LiteralPath $env:TR_HOST_PATH).Status.ToString()`) == "Valid"
}

func portable(ctx context.Context, dir string) (string, error) {
	final := filepath.Join(dir, "2.3.2")
	exe := filepath.Join(final, "TailRemote", "TailRemote.exe")
	if _, err := os.Stat(final); err == nil {
		if verified(ctx, exe) {
			return exe, nil
		}
		return "", unverified
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", hostURL, nil)
	client := http.Client{Timeout: time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) != 1 || r.URL.Scheme != "https" || r.URL.Host != "release-assets.githubusercontent.com" {
			return unverified
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return "", unverified
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil || res.StatusCode != 200 || fmt.Sprintf("%x", sha256.Sum256(data)) != archiveHash {
		return "", unverified
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", unverified
	}
	tmp, err := os.MkdirTemp(dir, "portable-")
	if err != nil {
		return "", unverified
	}
	defer os.RemoveAll(tmp)
	if os.CopyFS(tmp, z) != nil || !verified(ctx, filepath.Join(tmp, "TailRemote", "TailRemote.exe")) || os.Rename(tmp, final) != nil {
		return "", unverified
	}
	return exe, nil
}

func isolated(ctx context.Context, path string) bool {
	return powershell(ctx, path, `
if ((Get-Service MpsSvc).Status -ne 'Running') {exit 1}
$profiles = @(Get-NetFirewallProfile -PolicyStore ActiveStore)
if ($profiles.Count -ne 3 -or ($profiles | Where-Object Enabled -ne True)) {exit 1}
$r = Get-NetFirewallRule -PolicyStore ActiveStore -Name TailRemoteTailcatIsolation
if ($r.Enabled -ne 'True' -or $r.Direction -ne 'Inbound' -or $r.Action -ne 'Block' -or $r.Profile -ne 'Any') {exit 1}
$p = $r | Get-NetFirewallPortFilter
$a = $r | Get-NetFirewallAddressFilter
if ($p.Protocol -ne 'TCP' -or "$($p.LocalPort)" -ne 'Any' -or "$($p.RemotePort)" -ne 'Any') {exit 1}
if ("$($a.LocalAddress)" -ne 'Any' -or "$($a.RemoteAddress)" -ne 'Any') {exit 1}
if (($r | Get-NetFirewallApplicationFilter).Program -ne $env:TR_HOST_PATH) {exit 1}
if ("$(($r | Get-NetFirewallInterfaceFilter).InterfaceAlias)" -ne 'Any' -or ($r | Get-NetFirewallInterfaceTypeFilter).InterfaceType -ne 'Any') {exit 1}
if (($r | Get-NetFirewallServiceFilter).Service -ne 'Any') {exit 1}
'OK'`) == "OK"
}

func owner(ctx context.Context, port uint16) string {
	return powershell(ctx, "", `$c=Get-NetTCPConnection -State Listen -LocalPort `+strconv.Itoa(int(port))+`; if (@($c).Count -ne 1) {exit 1}; (Get-Process -Id $c.OwningProcess).Path`)
}

type host struct {
	Path         string
	Port         uint16
	Started      bool
	Stamp        int64
	base, cookie string
}

func settingsStamp() int64 {
	info, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "TailRemote", "settings.json"))
	if err != nil {
		return 0
	}
	return info.ModTime().UnixNano()
}

func (h *host) direct(ctx context.Context, on bool) error {
	res, err := localCall(ctx, hostAPI, "/api/direct", map[string]any{"enabled": on, "port": h.Port})
	if err == nil {
		res.Body.Close()
	}
	return err
}

func recoverHost(dir string) error {
	file := filepath.Join(dir, "restore.json")
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	var h host
	if err != nil || json.Unmarshal(data, &h) != nil {
		return pending
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	state, err := inspect(ctx)
	if err != nil || !strings.EqualFold(owner(ctx, 17581), h.Path) || !verified(ctx, h.Path) {
		return pending
	}
	if state.Direct.Enabled {
		if h.Stamp == 0 || settingsStamp() != h.Stamp || state.Direct.Port != h.Port || state.Connections != 0 || h.direct(ctx, false) != nil {
			return pending
		}
		state, err = inspect(ctx)
		if err != nil || state.Direct.Enabled {
			return pending
		}
	}
	if os.Remove(file) != nil {
		return pending
	}
	return nil
}

func prepare(ctx context.Context, dir, source string) (*host, error) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return nil, incompatible
	}
	state, err := inspect(ctx)
	h := &host{Path: owner(ctx, 17581)}
	if h.Path == "" {
		if err == nil {
			return nil, incompatible
		}
		switch source {
		case "portable":
			h.Path, err = portable(ctx, dir)
		case "installed":
			h.Path, err = exec.LookPath("TailRemote.exe")
		default:
			return nil, incompatible
		}
		if err != nil || !verified(ctx, h.Path) {
			return nil, unverified
		}
		if !isolated(ctx, h.Path) {
			return nil, exposed
		}
		cmd := exec.Command(h.Path, "--tray")
		if cmd.Start() != nil {
			return nil, incompatible
		}
		h.Started = true
		go cmd.Wait()
		for range 30 {
			select {
			case <-ctx.Done():
				return nil, incompatible
			case <-time.After(500 * time.Millisecond):
			}
			if state, err = inspect(ctx); err == nil {
				break
			}
		}
		if !strings.EqualFold(owner(ctx, 17581), h.Path) {
			return nil, incompatible
		}
	}
	if err != nil || state.Connections != 0 || !verified(ctx, h.Path) {
		return nil, incompatible
	}
	if !isolated(ctx, h.Path) {
		return nil, exposed
	}
	h.Port = state.Direct.Port
	if !state.Direct.Enabled {
		file := filepath.Join(dir, "restore.json")
		f, e := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, pending
		}
		e = json.NewEncoder(f).Encode(h)
		if f.Close() != nil || e != nil {
			return nil, pending
		}
		if h.direct(ctx, true) != nil {
			return nil, incompatible
		}
		h.Stamp = settingsStamp()
		data, _ := json.Marshal(h)
		if h.Stamp == 0 || os.WriteFile(file+".tmp", data, 0600) != nil || os.Rename(file+".tmp", file) != nil {
			return nil, pending
		}
		state, err = inspect(ctx)
	}
	if err != nil || !state.Direct.Enabled || state.Direct.Error != "" || state.Direct.Token == "" || state.Direct.Port != h.Port || !strings.EqualFold(owner(ctx, h.Port), h.Path) {
		return nil, incompatible
	}
	h.base = "http://127.0.0.1:" + strconv.Itoa(int(h.Port))
	res, err := localCall(ctx, h.base, "/api/auth", map[string]string{"token": state.Direct.Token})
	if err != nil {
		return nil, incompatible
	}
	defer res.Body.Close()
	for _, cookie := range res.Cookies() {
		if cookie.Name == "tr_direct" && cookie.Value == state.Direct.Token {
			h.cookie = "tr_direct=" + cookie.Value
			return h, nil
		}
	}
	return nil, incompatible
}
