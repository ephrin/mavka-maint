package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"local/mavka-maint/internal/app"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := app.Run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "mavka-maint:", err)
		os.Exit(1)
	}
}
