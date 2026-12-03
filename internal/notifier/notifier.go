// Package notifier posts Discord-format webhook alerts when a check changes
// state. Sending happens in the background so the scheduler never waits on a
// slow webhook.
package notifier

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// sendTimeout bounds one webhook request.
const sendTimeout = 5 * time.Second

// Notifier posts to a Discord webhook. An empty URL disables it.
type Notifier struct {
	url    string
	client *http.Client
	log    *slog.Logger
	wg     sync.WaitGroup
}

// New returns a Notifier. An empty webhookURL makes Notify a no-op.
func New(webhookURL string, log *slog.Logger) *Notifier {
	return &Notifier{
		url:    webhookURL,
		client: &http.Client{Timeout: sendTimeout},
		log:    log,
	}
}

// Enabled reports whether a webhook is configured.
func (n *Notifier) Enabled() bool {
	return n.url != ""
}

// Notify sends one alert in the background and returns immediately.
func (n *Notifier) Notify(checkName, status string, at time.Time) {
	if n.url == "" {
		return
	}

	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		if err := n.send(checkName, status, at); err != nil {
			n.log.Error("send webhook", "err", err)
		}
	}()
}

// Wait blocks until all in-flight alerts finish. It is meant for shutdown,
// never for the scheduler path.
func (n *Notifier) Wait() {
	n.wg.Wait()
}

func (n *Notifier) send(checkName, status string, at time.Time) error {
	content := fmt.Sprintf("**%s** is %s as of %s",
		checkName, status, at.UTC().Format(time.RFC3339))

	payload, err := json.Marshal(map[string]string{"content": content})
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodPost, n.url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %s", resp.Status)
	}

	return nil
}
