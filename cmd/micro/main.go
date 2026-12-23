package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/qubeekio/micro/cli"
	micro "github.com/qubeekio/micro/core"
	"github.com/qubeekio/micro/pkg/version"
	"github.com/spf13/cobra"
)

func command() *cobra.Command {
	root := &cobra.Command{Use: "micro", Short: "Manifest-driven content server", Version: version.Version, SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(&cobra.Command{Use: "init", Args: cobra.NoArgs, Short: "Create collections/articles.yaml, compose.yaml, data/ and private .micro.env tokens in this directory", RunE: func(cmd *cobra.Command, _ []string) error {
		if err := initProject(); err != nil {
			return err
		}
		fmt.Fprintln(cmd.OutOrStdout(), "Created collections/articles.yaml, compose.yaml, data/ and .micro.env. Keep .micro.env private and out of version control.")
		return nil
	}})
	root.AddCommand(&cobra.Command{Use: "validate", Args: cobra.NoArgs, Short: "Validate APP_SCHEMA_DIR without writing data", RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := projectConfig(cmd.Name())
		if err != nil {
			return err
		}
		s, err := micro.Validate(cfg.SchemaDir)
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Validated %d collections\n", len(s))
		return nil
	}}, &cobra.Command{Use: "serve", Args: cobra.NoArgs, Short: "Start public and authenticated management listeners", RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := projectConfig(cmd.Name())
		if err != nil {
			return err
		}
		var level slog.Level
		if level.UnmarshalText([]byte(cfg.LogLevel)) != nil {
			return errors.New("invalid APP_LOG_LEVEL")
		}
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
		if cfg.Site != "" {
			return errors.New("APP_SITE requires a site-specific distribution")
		}
		return micro.Run(cfg, micro.Extension{})
	}})
	root.AddCommand(cli.SchemaCommand(), cli.I18nCommand(), cli.MediaCommand(), &cobra.Command{
		Use: "healthcheck", Args: cobra.NoArgs, Short: "Check readiness of every enabled listener",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := projectConfig(cmd.Name())
			if err != nil {
				return err
			}
			return healthcheck(cmd.Context(), cfg)
		},
	})
	return root
}
func main() {
	if err := command().Execute(); err != nil {
		slog.Error("micro failed", "error", err)
		os.Exit(1)
	}
}
