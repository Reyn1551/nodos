package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/reynboo/nodos/agent/client"
	"github.com/reynboo/nodos/internal/protocol"
)

func main() {
	serverURL := flag.String("server", "http://127.0.0.1:8080", "Control plane base URL")
	token := flag.String("token", "", "One-time bootstrap enrollment token")
	nodeName := flag.String("node-name", "", "Custom node display name")
	configPath := flag.String("config", "./data/agent.json", "Path to persistent agent credentials JSON")
	enrollOnly := flag.Bool("enroll-only", false, "Enroll, save config, and exit")
	showVersion := flag.Bool("version", false, "Print the agent version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(protocol.AgentVersion)
		return
	}

	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(12 << 20)
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := client.LoadConfig(*configPath)
	if err != nil || *token != "" {
		if *token == "" {
			log.Error("agent config not found and --token not provided", "config", *configPath)
			os.Exit(1)
		}
		cfg, err = client.Enroll(ctx, *serverURL, *token, *nodeName)
		if err != nil {
			log.Error("failed to enroll agent", "err", err)
			os.Exit(1)
		}
		if err := client.SaveConfig(*configPath, cfg); err != nil {
			log.Error("failed to save agent config", "err", err)
			os.Exit(1)
		}
		log.Info("agent enrolled successfully", "node_id", cfg.NodeID, "name", cfg.NodeName, "config", *configPath)
	}

	if *enrollOnly {
		return
	}

	runner := client.NewRunner(cfg, *configPath, protocol.AgentVersion, log)
	runner.Run(ctx)
}
