package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"autofund/internal/api"
	"autofund/internal/service"
	"autofund/internal/store"
	"autofund/internal/task"
)

// Config holds the server configuration.
type Config struct {
	Addr         string
	DataPath     string
	TaskInterval time.Duration
}

// Server is the composition root: it wires the store, services, HTTP handlers,
// and background scheduler, and manages their lifecycle.
type Server struct {
	httpServer *http.Server
	scheduler  *task.Scheduler
	store      *store.Store
}

// New creates and configures a Server from the given config.
func New(cfg Config) (*Server, error) {
	st, err := store.New(cfg.DataPath)
	if err != nil {
		return nil, err
	}
	clock := service.DefaultClock()
	idGen := service.DefaultIDGenerator("id")

	apps := service.NewApplicationService(st, clock, idGen)
	reviews := service.NewReviewService(st, clock, idGen)
	finance := service.NewFinanceService(st, clock, idGen)

	handler := api.NewHandler(apps, reviews, finance)
	router := api.NewRouter(handler)

	sched := task.NewScheduler(st, apps, reviews, finance, clock, cfg.TaskInterval)

	srv := &Server{
		httpServer: &http.Server{
			Addr:         cfg.Addr,
			Handler:      router,
			ReadTimeout:  15 * time.Second,
			WriteTimeout: 15 * time.Second,
			IdleTimeout:  60 * time.Second,
		},
		scheduler: sched,
		store:     st,
	}
	return srv, nil
}

// Start launches the HTTP server and background scheduler.
func (s *Server) Start() error {
	s.scheduler.Start()
	log.Printf("HTTP server listening on %s", s.httpServer.Addr)
	if err := s.httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown gracefully stops the HTTP server and scheduler.
func (s *Server) Shutdown(ctx context.Context) error {
	s.scheduler.Stop()
	return s.httpServer.Shutdown(ctx)
}
