package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsModules(t *testing.T) {
	if os.PathSeparator != '\\' {
		t.Skip("僅適用於 Windows")
	}
	t.Setenv("PSModulePath", t.TempDir())
	if powershell(t.Context(), "", `(Get-Command Get-AuthenticodeSignature).Source`) != "Microsoft.PowerShell.Security" {
		t.Fatal("無法載入 Windows PowerShell 簽章模組")
	}
}

func TestHostRecovery(t *testing.T) {
	dir := t.TempDir()
	h := host{Path: "test", Port: 7444, Started: true, Stamp: 1, cookie: "tr_direct=secret"}
	data, err := json.Marshal(h)
	if err != nil || strings.Contains(string(data), "secret") || recoverHost(dir) != nil {
		t.Fatal("復原紀錄錯誤")
	}
	if os.WriteFile(filepath.Join(dir, "restore.json"), []byte("{"), 0600) != nil || recoverHost(dir) != pending {
		t.Fatal("不可忽略不完整的復原紀錄")
	}
	if os.Mkdir(filepath.Join(dir, "2.3.2"), 0700) != nil {
		t.Fatal("準備失敗")
	}
	if _, err := portable(t.Context(), dir); err != unverified {
		t.Fatal("不可沿用未驗證版本")
	}
}
