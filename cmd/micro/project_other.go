//go:build !unix

package main

import (
	"errors"

	micro "github.com/qubeekio/micro/core"
)

func initProject() error { return errors.New("init requires Unix file ownership and permissions") }

func projectConfig(string) (*micro.Config, error) { return micro.Load() }
