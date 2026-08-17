package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"autofund/internal/server"
)

func main() {
	addr := flag.String("addr", ":58494", "HTTP listen address")
	dataPath := flag.String("data", os.Getenv("AUTOFUND_DATA_PATH"), "path to JSON persistence file (empty = in-memory)")
	taskInterval := flag.Duration("task-interval", 10*time.Second, "background task interval")
	flag.Parse()

	if v := os.Getenv("AUTOFUND_ADDR"); v != "" {
		*addr = v
	}
	if v := os.Getenv("AUTOFUND_TASK_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			*taskInterval = d
		}
	}

	srv, err := server.New(server.Config{
		Addr:         *addr,
		DataPath:     *dataPath,
		TaskInterval: *taskInterval,
	})
	if err != nil {
		log.Fatalf("failed to create server: %v", err)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		if err := srv.Start(); err != nil {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-sigCh
	log.Println("shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
	log.Println("server stopped")
}
