// Package app wires providers, persistent stores and service lifetimes.
package app

import (
	"context"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/demo"
)

type Service = service.Service
type Engine = service.Engine
type Demo = demo.Demo

var ErrLibraryLoading = service.ErrLibraryLoading
var ErrLibraryNotConnected = service.ErrLibraryNotConnected
var ErrLyricsFallbackConsentRequired = service.ErrLyricsFallbackConsentRequired

func New(ctx context.Context, store *library.Store, engine Engine, dir, account string) *Service {
	return service.New(ctx, store, engine, dir, account)
}
func NewDemo() *Demo                            { return demo.NewDemo() }
func LastAccount(dir string) string             { return service.LastAccount(dir) }
func CanonicalURI(input string) (string, error) { return service.CanonicalURI(input) }
