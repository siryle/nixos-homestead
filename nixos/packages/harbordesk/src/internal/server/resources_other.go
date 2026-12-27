//go:build !linux

package server

import (
	"errors"
	"net/http"
)

func (s *Server) storageInsights(*http.Request) (any, error) { return nil, errors.New("需要 Linux") }
func resourceSnapshot(*http.Request) (any, error)            { return nil, errors.New("资源监控需要 Linux") }
