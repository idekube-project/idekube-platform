package main

import (
	"fmt"
	"os"

	"github.com/idekube-project/idekube-platform/internal/config"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	schema, err := config.Schema()
	if err != nil {
		return err
	}
	if _, err := os.Stdout.Write(schema); err != nil {
		return fmt.Errorf("write config schema: %w", err)
	}
	return nil
}
