// Command check is a tiny temporary tool for Phase 1. It runs one HTTP check
// and prints the result, so the checker can be tried from the command line.
// It will be removed once the agent (Phase 3) can run checks.
//
// Usage:
//
//	go run ./cmd/check <url> [expected status]
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/raqeebanjum/distributed-monitoring-system/internal/checker"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./cmd/check <url> [expected status]")
		os.Exit(2)
	}

	rawURL := os.Args[1]
	expected := 200
	if len(os.Args) > 2 {
		n, err := strconv.Atoi(os.Args[2])
		if err != nil {
			fmt.Fprintf(os.Stderr, "expected status must be a number, got %q\n", os.Args[2])
			os.Exit(2)
		}
		expected = n
	}

	// NotifyContext returns a context that is cancelled when Ctrl-C is
	// pressed. Passing it to the checker means the request is abandoned
	// immediately instead of waiting for the timeout.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// 10 seconds is the server's default check timeout (PROJECT.md section 7).
	result := checker.New(10 * time.Second).Check(ctx, rawURL, expected)

	status := "up"
	if !result.OK {
		status = "down"
	}

	fmt.Printf("url:     %s\n", rawURL)
	fmt.Printf("status:  %s\n", status)
	fmt.Printf("code:    %d\n", result.StatusCode)
	fmt.Printf("latency: %d ms\n", result.LatencyMS)
	if result.Error != "" {
		fmt.Printf("error:   %s\n", result.Error)
	}
}
