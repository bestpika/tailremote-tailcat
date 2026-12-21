package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCLI(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if !errors.Is(run(ctx, []string{"status"}, dir), unavailable) {
		t.Fatal("尚未啟動")
	}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"gui", "--no-browser"}, dir) }()
	record := filepath.Join(dir, "control.json")
	for {
		if info, err := os.Stat(record); err == nil && info.Size() > 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, args := range [][]string{{"status", "--json"}, {"stop", "--funnel"}, {"stop"}} {
		if err := run(ctx, args, dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"approve", "../wrong"}, {"disconnect", "AAAAAAAAAAAA"}, {"stop", "--tsnet", "--funnel"}, {"connect", "secret"}} {
		if run(ctx, args, dir) == nil {
			t.Fatal(args)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatal("未刪除管理憑證")
	}
}
