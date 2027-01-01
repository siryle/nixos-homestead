//go:build !linux

package server

import "context"

func (s *Server) watchActivity(ctx context.Context) { <-ctx.Done() }
