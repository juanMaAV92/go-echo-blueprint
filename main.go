// Command go-blueprint runs the service. With the argument "migrate" it only applies the
// migrations and ends.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/juanMaAV92/go-blueprint/internal/app"
	"github.com/juanMaAV92/go-blueprint/internal/config"
	"github.com/juanMaAV92/go-utils/logger"
	"github.com/juanMaAV92/go-utils/telemetry"
)

func main() {
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	cfg, err := config.Load()
	environment := cfg.Environment
	if err != nil {
		environment = os.Getenv("ENVIRONMENT")
	}
	log := logger.New(config.ServiceName, environment)
	ctx := context.Background()
	if err == nil {
		switch command {
		case "serve":
			err = serve(ctx, cfg, log)
		case "migrate":
			err = app.Migrate(ctx, cfg)
		default:
			err = fmt.Errorf("unknown command %q: use serve or migrate", command)
		}
	}
	if err != nil {
		log.Fatal(ctx, "main."+command, "the service ended with an error", "error", err)
	}
}

func serve(ctx context.Context, cfg config.Config, log logger.Logger) error {
	flush, err := telemetry.InitTelemetry(ctx, telemetry.Config{
		ServiceName: config.ServiceName, Environment: cfg.Environment,
		Endpoint: cfg.TraceEndpoint, Insecure: cfg.TraceInsecure, SampleRate: cfg.TraceRatio,
	})
	if err != nil {
		return err
	}
	defer func() { // the last thing, so that the traces of the shutdown are sent too
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if flushErr := flush(ctx); flushErr != nil {
			log.Warning(ctx, "main.traces", "some traces were not sent", "error", flushErr)
		}
	}()
	a, err := app.New(ctx, cfg, log)
	if err != nil {
		return err
	}
	return a.Run(ctx)
}
