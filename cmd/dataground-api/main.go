package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const defaultAddress = "127.0.0.1:8082"

type apiRuntime struct {
	handler           http.Handler
	closeDatabase     func()
	securityLifecycle func(context.Context) error
	mode              string
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := runAPI(logger); err != nil {
		logger.Error("DataGround API stopped", "error", err)
		os.Exit(1)
	}
}

func runAPI(logger *slog.Logger) error {
	if logger == nil {
		return errors.New("API logger is required")
	}
	address := os.Getenv("DATAGROUND_HTTP_ADDRESS")
	if address == "" {
		address = defaultAddress
	}

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()

	runtime, err := assembleAPIRuntime(ctx, address)
	if err != nil {
		return err
	}
	defer runtime.Close()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("bind API listener: %w", err)
	}
	server := &http.Server{
		Addr:              address,
		Handler:           runtime.handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	logger.Info("starting DataGround API", "address", address, "mode", runtime.mode)
	return serveAPIRuntime(ctx, cancel, logger, server, listener, runtime.securityLifecycle)
}

func serveAPIRuntime(
	ctx context.Context,
	cancel context.CancelFunc,
	logger *slog.Logger,
	server *http.Server,
	listener net.Listener,
	securityLifecycle func(context.Context) error,
) error {
	serveErrors := make(chan error, 1)
	go func() { serveErrors <- server.Serve(listener) }()
	var lifecycleErrors chan error
	if securityLifecycle != nil {
		lifecycleErrors = make(chan error, 1)
		go func() {
			lifecycleErrors <- securityLifecycle(ctx)
		}()
	}

	serveDone := false
	lifecycleDone := securityLifecycle == nil
	var result error
	select {
	case serveErr := <-serveErrors:
		serveDone = true
		if serveErr == nil || !errors.Is(serveErr, http.ErrServerClosed) {
			result = fmt.Errorf("HTTP server failed: %w", serveErr)
		}
	case lifecycleErr := <-lifecycleErrors:
		lifecycleDone = true
		if lifecycleErr == nil {
			result = errors.New("API security lifecycle stopped unexpectedly")
		} else if errors.Is(lifecycleErr, context.Canceled) && ctx.Err() == nil {
			result = errors.New("API security lifecycle cancelled without its owner")
		} else if !errors.Is(lifecycleErr, context.Canceled) {
			result = fmt.Errorf("API security lifecycle failed: %w", lifecycleErr)
		}
	case <-ctx.Done():
	}
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	shutdownErr := server.Shutdown(shutdownCtx)
	shutdownCancel()
	if shutdownErr != nil {
		logger.Error("HTTP server shutdown failed", "error", shutdownErr)
		_ = server.Close()
		if result == nil {
			result = shutdownErr
		}
	}
	if !serveDone {
		if serveErr := <-serveErrors; serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) && result == nil {
			result = fmt.Errorf("HTTP server failed: %w", serveErr)
		}
	}
	if !lifecycleDone {
		if lifecycleErr := <-lifecycleErrors; lifecycleErr != nil &&
			!errors.Is(lifecycleErr, context.Canceled) && result == nil {
			result = fmt.Errorf("API security lifecycle failed: %w", lifecycleErr)
		}
	}
	return result
}
