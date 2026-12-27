//go:build !linux

package server

import "net/http"

func (s *Server) recycle(r *http.Request) (any, error) { return []any{}, nil }
