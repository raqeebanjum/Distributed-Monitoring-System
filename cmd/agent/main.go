// Command agent runs the checks assigned to it and reports the results back
// to the server. It only makes outbound HTTP requests: no listening ports, no
// UI.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

// version is sent with every heartbeat.
const version = "0.1.0"

func main() {
	// slog writes structured logs. This handler writes to stdout, as the brief
	// asks, so the output can be piped or collected by Docker.
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	serverURL := os.Getenv("SERVER_URL")
	key := os.Getenv("AGENT_KEY")

	if serverURL == "" {
		fmt.Fprintln(os.Stderr, "agent: SERVER_URL is required, for example http://localhost:8080")
		os.Exit(1)
	}
	if key == "" {
		fmt.Fprintln(os.Stderr, "agent: AGENT_KEY is required; copy it when you create the agent")
		os.Exit(1)
	}

	pollEvery := 30 * time.Second
	if v := os.Getenv("POLL_SECONDS"); v != "" {
		seconds, err := strconv.Atoi(v)
		if err != nil || seconds < 1 {
			fmt.Fprintf(os.Stderr, "agent: POLL_SECONDS must be a whole number of seconds, got %q\n", v)
			os.Exit(1)
		}
		pollEvery = time.Duration(seconds) * time.Second
	}

	// NotifyContext returns a context that is cancelled on Ctrl-C or SIGTERM.
	// Docker sends SIGTERM when it stops a container, so both are handled.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	newAgent(serverURL, key, pollEvery, log).run(ctx)
}
