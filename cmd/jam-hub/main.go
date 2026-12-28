// Command jam-hub is the signal hub's webhook receiver
// (usage/jam-hub/receiver.md): it checks a GitHub or GitLab webhook,
// reduces it to one signal, and publishes it to the hub's topic. It has no
// store and no state, and runs on Cloud Run (usage/jam-hub/gcp.md). Its
// config is the environment: JAM_HUB_TOPIC, JAM_HUB_SOURCES, one
// JAM_HUB_SECRET_<NAME> per source, and PORT.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gocloud.dev/pubsub"
	_ "gocloud.dev/pubsub/gcppubsub" // gcppubsub:// topics
	_ "gocloud.dev/pubsub/mempubsub" // mem:// topics, for tests
)

var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version":
			fmt.Println(version)
			return
		default:
			fmt.Fprintln(os.Stderr, "usage: jam-hub [version] (config is the environment; see usage/jam-hub/receiver.md)")
			os.Exit(2)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Getenv, os.Stderr))
}

// run loads the config, opens the topic, and serves on $PORT (default
// 8080) until ctx is done. It refuses to start on a bad config.
func run(ctx context.Context, getenv func(string) string, stderr io.Writer) int {
	log := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{ReplaceAttr: cloudLogging}))
	cfg, err := loadConfig(getenv)
	if err != nil {
		log.Error("jam-hub: not started", "err", err)
		return 1
	}
	for _, name := range cfg.Skipped {
		log.Warn("jam-hub: skipping a linear source: Jam reads no tracker", "source", name)
	}
	port := getenv("PORT")
	if port == "" {
		port = "8080"
	}
	h := newHub(cfg, log)
	srv := &http.Server{
		Handler:           h.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
	}
	ln, err := net.Listen("tcp", ":"+port)
	if err != nil {
		log.Error("jam-hub: not started", "err", err)
		return 1
	}
	topic, err := pubsub.OpenTopic(ctx, cfg.Topic)
	if err != nil {
		_ = ln.Close()
		log.Error("jam-hub: not started: open topic", "err", err)
		return 1
	}
	h.ready(topic)

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	log.Info("jam-hub: serving", "version", version, "port", port, "sources", len(cfg.Sources))

	code := 0
	select {
	case <-ctx.Done():
	case err := <-served:
		log.Error("jam-hub: serve failed", "err", err)
		code = 1
	}
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Warn("jam-hub: shutdown", "err", err)
	}
	if err := topic.Shutdown(shut); err != nil {
		log.Warn("jam-hub: topic shutdown", "err", err)
	}
	return code
}

// cloudLogging names a record's level and message as Cloud Logging reads
// them from a JSON log line: severity and message.
func cloudLogging(groups []string, a slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return a
	}
	switch a.Key {
	case slog.LevelKey:
		a.Key = "severity"
	case slog.MessageKey:
		a.Key = "message"
	}
	return a
}
