package main

import (
	"fmt"
	"os"
	"slices"
)

// 發布時由標籤覆寫。
var version = "2026.355.1"

func main() {
	switch {
	case slices.Equal(os.Args[1:], []string{"version"}):
		fmt.Println(version)
	case slices.Equal(os.Args[1:], []string{"version", "--json"}):
		fmt.Printf("{\"version\":%q}\n", version)
	default:
		fmt.Println("tailremote-tailcat version [--json]")
	}
}
