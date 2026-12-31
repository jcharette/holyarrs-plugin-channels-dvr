package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"holyarrs-plugin-channels-dvr/internal/app"
	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/match"
)

func main() {
	probe := flag.Bool("probe", false, "run a read-only check against Channels DVR and exit")
	probeQuery := flag.String("query", "Star Wars", "guide search query used with -probe")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load(os.Getenv, !*probe)
	if err != nil {
		log.Error("configuration error", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if *probe {
		if err := runProbe(ctx, cfg, *probeQuery); err != nil {
			log.Error("probe failed", "err", strings.NewReplacer("\r", " ", "\n", " ").Replace(err.Error()))
			os.Exit(1)
		}
		return
	}

	a := app.New(cfg, log)
	a.SetStdin(os.Stdin)
	if err := a.Run(ctx); err != nil {
		log.Error("plugin stopped with error", "err", err)
		os.Exit(1)
	}
}

func runProbe(ctx context.Context, cfg config.Config, query string) error {
	pCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	client := channels.NewClient(cfg.ChannelsURL)
	status, err := client.Status(pCtx)
	if err != nil {
		return fmt.Errorf("status: %w", err)
	}
	dvr, err := client.DVRInfo(pCtx)
	if err != nil {
		return fmt.Errorf("dvr: %w", err)
	}
	lineups, err := client.Lineups(pCtx)
	if err != nil {
		return fmt.Errorf("lineups: %w", err)
	}
	jobs, err := client.Jobs(pCtx)
	if err != nil {
		return fmt.Errorf("jobs: %w", err)
	}
	rules, err := client.Rules(pCtx)
	if err != nil {
		return fmt.Errorf("rules: %w", err)
	}
	rawAirings, err := client.SearchAirings(pCtx, query)
	if err != nil {
		return fmt.Errorf("search %q: %w", query, err)
	}

	filter := match.NewSourceFilter(cfg.ExcludeSources)
	excluded := 0
	kept := 0
	for _, a := range rawAirings {
		if filter.Excluded(a) {
			excluded++
		} else {
			kept++
		}
	}

	summary := map[string]any{
		"channels_url": cfg.ChannelsURL,
		"version":      status.Version,
		"dvr_status":   dvr.Status,
		"lineups":      len(lineups),
		"jobs":         len(jobs),
		"rules":        len(rules),
		"files":        dvr.Stats.Files,
		"probe_query":  query,
		"airings_kept": kept,
		"airings_excl": excluded,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(summary)
}
